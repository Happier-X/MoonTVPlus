package main

// 站点 API 客户端：集中在这里，字段与错误语义照搬仓库现有契约。
//
//	登录        POST /api/login            {username?, password} -> {ok, token, auth}
//	搜索        GET  /api/search?q=        -> {results: SearchResult[]}
//	详情        GET  /api/detail?source=&id=          -> SearchResult（含 proxyMode）
//	播放取集    GET  /api/source-detail?source=&id=&fresh=1 -> SearchResult
//	续期        POST /api/auth/refresh     Authorization: Bearer -> {ok, token}
//	播放记录    POST /api/playrecords      {key, record}
//
// 约定：token 只在内存与本地会话存储中，不打印、不写日志、不进错误信息。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"
)

func platformUserAgent() string {
	if runtime.GOOS == "windows" {
		// Use the direct media API response. Android retains its existing proxy opt-in.
		return "MoonTVPlus-MyGo/1.0 (Windows)"
	}
	return appUserAgent
}

const (
	appUserAgent = "MoonTVPlus App/0.3.1 (Android; MyGo)"
	maxAPIRead   = 8 << 20 // 8 MiB，防止异常响应占满内存
)

var (
	errBaseNotHTTPS  = errors.New("站点地址无效，请使用 HTTPS 或局域网 HTTP。")
	errRedirectPlain = errors.New("站点重定向到了未经授权的明文地址。")
)

// searchResult 是 SearchResult 的首版子集：只取界面会显示和播放要用的字段。
// 字段来源：src/lib/types.ts:228-258。
type searchResult struct {
	aggregate     bool
	routeEpisode  string
	qualities     []streamQuality
	skip          *skipConfig
	short         bool
	live          bool
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Poster        string   `json:"poster"`
	Year          string   `json:"year"`
	Class         string   `json:"class,omitempty"`
	TypeName      string   `json:"type_name"`
	Remarks       string   `json:"vod_remarks"`
	Desc          string   `json:"desc"`
	DoubanID      int64    `json:"douban_id"`
	Source        string   `json:"source"`
	SourceName    string   `json:"source_name"`
	Episodes      []string `json:"episodes"`
	EpisodeTitles []string `json:"episodes_titles"`
	Weight        float64  `json:"weight"`
	ProxyMode     bool     `json:"proxyMode"`
}

// loginAuth 是登录响应里 auth 的首版子集。
type loginAuth struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

type loginResult struct {
	OK    bool      `json:"ok"`
	Token string    `json:"token"`
	Auth  loginAuth `json:"auth"`
}

// playRecord 是 PlayRecord 的首版子集，字段来源 src/lib/types.ts:4-22；
// key 由 source + "+" + id 组成，来源 src/lib/db.client.ts:657-659。
type playRecord struct {
	LiveOrigin    string  `json:"origin,omitempty"`
	IsShort       bool    `json:"is_duanju,omitempty"`
	Title         string  `json:"title"`
	SourceName    string  `json:"source_name"`
	Cover         string  `json:"cover"`
	Year          string  `json:"year"`
	Index         int     `json:"index"`
	TotalEpisodes int     `json:"total_episodes"`
	PlayTime      float64 `json:"play_time"`
	TotalTime     float64 `json:"total_time"`
	SaveTime      int64   `json:"save_time"`
	SearchTitle   string  `json:"search_title"`
}

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("站点返回 %d：%s", e.Status, e.Message)
}

var errSessionExpired = errors.New("登录会话已过期，请重新登录")

func isUnauthorized(err error) bool {
	var target *apiError
	return errors.As(err, &target) && target.Status == http.StatusUnauthorized
}

func isSessionFailure(err error) bool {
	return errors.Is(err, errSessionExpired) || isUnauthorized(err)
}

type apiClient struct {
	scope       *sourceScope
	base        string
	http        *http.Client
	mu          sync.RWMutex
	token       string
	renewMu     sync.Mutex
	historyMu   sync.Mutex
	historyTail chan struct{}
	// onRenew 在续期拿到新 token 后调用，用来把新会话写回本地存储；可为 nil。
	onRenew func(string)
}

// Reserve mutation order before starting background work.
func (c *apiClient) queueHistoryMutation(mutate func() error) func() error {
	c.historyMu.Lock()
	previous := c.historyTail
	done := make(chan struct{})
	c.historyTail = done
	c.historyMu.Unlock()
	return func() error {
		defer close(done)
		if previous != nil {
			<-previous
		}
		return mutate()
	}
}

func (c *apiClient) waitHistoryMutations(ctx context.Context) error {
	c.historyMu.Lock()
	tail := c.historyTail
	c.historyMu.Unlock()
	if tail != nil {
		select {
		case <-tail:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func newAPIClient(base, token string) *apiClient {
	return &apiClient{
		base:  strings.TrimRight(strings.TrimSpace(base), "/"),
		token: token,
		http:  newHTTPSClient(),
	}
}

var errSiteWarning = errors.New("站点未配置访问控制，请联系管理员设置 PASSWORD 后重试")

// Keep redirects on the configured host and prevent HTTPS downgrades.
func newHTTPSClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" && (len(via) == 0 || via[0].URL.Scheme != "http" || !allowLANHTTP(req.URL.Hostname())) {
				return errRedirectPlain
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return errors.New("站点重定向到了其他域名")
			}
			if req.URL.Path == "/warning" {
				return errSiteWarning
			}
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			return nil
		},
	}
}

// checkBase 在发请求前再确认一次站点地址，是与 normalizeSiteURL 对称的防线：
// Apply the same channel policy even when a caller bypasses login validation.
func (c *apiClient) checkBase() error {
	if c.base == "" {
		return errors.New("还没有配置站点地址")
	}
	if base, err := normalizeSiteURL(c.base); err != nil || base != c.base {
		return errBaseNotHTTPS
	}
	return nil
}

func (c *apiClient) currentToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

func (c *apiClient) setToken(token string) {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
}

func (c *apiClient) login(ctx context.Context, username, password string) (loginResult, error) {
	payload := map[string]string{"password": password}
	if strings.TrimSpace(username) != "" {
		payload["username"] = strings.TrimSpace(username)
	}
	data, err := c.doOnce(ctx, http.MethodPost, "/api/login", payload)
	if err != nil {
		return loginResult{}, err
	}
	var out loginResult
	if err := json.Unmarshal(data, &out); err != nil {
		return loginResult{}, fmt.Errorf("登录响应格式无效：%w", err)
	}
	if out.OK && out.Token == "" {
		resp, err := c.open(ctx, "GET", "/", "text/html", nil)
		if err == nil {
			resp.Body.Close()
		} else if errors.Is(err, errSiteWarning) {
			return loginResult{}, errSiteWarning
		}
	}
	return out, nil
}

func (c *apiClient) search(ctx context.Context, query string) ([]searchResult, error) {
	return c.searchScoped(ctx, query, false)
}

func (c *apiClient) searchScoped(ctx context.Context, query string, special bool) ([]searchResult, error) {
	path := "/api/search?q=" + url.QueryEscape(query)
	if special {
		if !c.scope.enabled() {
			return nil, errSpecialDisabled
		}
		path += "&special=1"
	}
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Results []searchResult `json:"results"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("搜索响应格式无效：%w", err)
	}
	return c.scope.filter(out.Results, special), nil
}

// detail 取详情；fresh 为真时走播放页专用的 /api/source-detail 并带 fresh=1，
// 与网页一致，通过 fresh 参数绕过分集缓存。
func (c *apiClient) detail(ctx context.Context, source, id string, fresh bool) (searchResult, error) {
	out, err := c.detailMetadata(ctx, source, id, fresh)
	if err == nil && len(out.Episodes) == 0 {
		return searchResult{}, errors.New("该片源没有可播放的分集")
	}
	return out, err
}

func (c *apiClient) detailMetadata(ctx context.Context, source, id string, fresh bool) (searchResult, error) {
	if source == "directplay" {
		return directPlaybackDetail(id)
	}
	path := "/api/detail?source=" + url.QueryEscape(source) + "&id=" + url.QueryEscape(id)
	if fresh {
		path = "/api/source-detail?source=" + url.QueryEscape(source) +
			"&id=" + url.QueryEscape(id) + "&fresh=1"
	}
	if c.scope.special(source) {
		if !c.scope.enabled() {
			return searchResult{}, errSpecialDisabled
		}
		path += "&special=1"
	}
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return searchResult{}, err
	}
	var out searchResult
	if err := json.Unmarshal(data, &out); err != nil {
		return searchResult{}, fmt.Errorf("详情响应格式无效：%w", err)
	}
	return out, nil
}

// Web history stores a direct link as a Base58-encoded URL in the record ID.
func directPlaybackDetail(id string) (searchResult, error) {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	const maxEncodedURL = 16 * 1024
	if id == "" || len(id) > maxEncodedURL {
		return searchResult{}, errors.New("直链地址格式无效")
	}
	var decoded, digit big.Int
	base := big.NewInt(58)
	for _, char := range id {
		index := strings.IndexRune(alphabet, char)
		if index < 0 {
			return searchResult{}, errors.New("直链地址格式无效")
		}
		decoded.Mul(&decoded, base)
		decoded.Add(&decoded, digit.SetInt64(int64(index)))
	}
	// URL strings cannot start with a NUL byte (encoded as a leading 1).
	address := string(decoded.Bytes())
	if strings.HasPrefix(id, "1") || !isAllowedPlaybackURL(address) {
		return searchResult{}, errors.New("直链地址不符合播放要求")
	}
	return searchResult{ID: id, Source: "directplay", SourceName: "直链", Title: "直链播放", Episodes: []string{address}}, nil
}

func (c *apiClient) savePlayRecord(ctx context.Context, source, id string, record playRecord) error {
	body := map[string]any{
		"key":    source + "+" + id,
		"record": record,
	}
	_, err := c.do(ctx, http.MethodPost, playRecordsPath, body)
	return err
}

// do 发一次请求；遇到 401 且本地有 token 时，先续期再重试一次。
func (c *apiClient) do(ctx context.Context, method, path string, in any) ([]byte, error) {
	before := c.currentToken()
	data, err := c.doOnce(ctx, method, path, in)
	if err == nil {
		return data, nil
	}
	if !isUnauthorized(err) || c.currentToken() == "" || strings.HasPrefix(path, "/api/login") {
		return nil, err
	}
	if refreshErr := c.refreshIfCurrent(ctx, before); refreshErr != nil {
		return nil, refreshErr
	}
	return c.doOnce(ctx, method, path, in)
}

func (c *apiClient) doOnce(ctx context.Context, method, path string, in any) ([]byte, error) {
	resp, err := c.open(ctx, method, path, "*/*", in)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIRead))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &apiError{Status: resp.StatusCode, Message: serverMessage(data)}
	}
	return data, nil
}

func (c *apiClient) open(ctx context.Context, method, path, accept string, in any) (*http.Response, error) {
	if err := c.checkBase(); err != nil {
		return nil, err
	}
	var body io.Reader
	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", platformUserAgent())
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token := c.currentToken(); token != "" {
		// 站点以 auth cookie 为主要会话载体（src/lib/auth.ts:64-72），
		// 同时提供 Cookie，兼容使用该载体的站点；
		// Authorization 是站点同时支持的另一种写法（src/lib/auth.ts:16-30）。
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Cookie", "auth="+token)
	}

	if req.URL.Query().Get("special") == "1" && c.scope.enabled() {
		req.AddCookie(&http.Cookie{Name: "special_source", Value: "1"})
	}
	if path == "/api/ai/chat" {
		// Use the chat context for the entire stream, including slow generation.
		client := *c.http
		client.Timeout = 90 * time.Second
		return client.Do(req)
	}
	return c.http.Do(req)
}

func (c *apiClient) refreshIfCurrent(ctx context.Context, previous string) error {
	c.renewMu.Lock()
	defer c.renewMu.Unlock()
	token := c.currentToken()
	if token == "" {
		return errSessionExpired
	}
	if token != previous {
		return nil
	}
	return c.refresh(ctx)
}

func (c *apiClient) refresh(ctx context.Context) error {
	if err := c.checkBase(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/auth/refresh", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", platformUserAgent())
	token := c.currentToken()
	if token == "" {
		return errSessionExpired
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cookie", "auth="+token)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIRead))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return errSessionExpired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &apiError{Status: resp.StatusCode, Message: serverMessage(data)}
	}
	var out loginResult
	if err := json.Unmarshal(data, &out); err != nil {
		return fmt.Errorf("续期响应格式无效：%w", err)
	}
	if out.Token == "" {
		return errSessionExpired
	}
	c.mu.Lock()
	if c.token != token {
		c.mu.Unlock()
		return errSessionExpired
	}
	c.token = out.Token
	c.mu.Unlock()
	if c.onRenew != nil {
		c.onRenew(out.Token)
	}
	return nil
}

// serverMessage 只取站点给的 error 文案，截断后返回，不把响应头或 token 带进错误。
func serverMessage(data []byte) string {
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &payload); err == nil && strings.TrimSpace(payload.Error) != "" {
		return truncateRunes(payload.Error, 160)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "（无响应内容）"
	}
	return truncateRunes(text, 160)
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
