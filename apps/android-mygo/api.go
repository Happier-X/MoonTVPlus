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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	appUserAgent = "MoonTVPlus APP/MyGo-0.2.2 (Android; preview)"
	maxAPIRead   = 8 << 20 // 8 MiB，防止异常响应占满内存
)

var (
	errRedirectPlain = errors.New("站点尝试从 HTTPS 重定向到明文 HTTP")
)

// searchResult 是 SearchResult 的首版子集：只取界面会显示和播放要用的字段。
// 字段来源：src/lib/types.ts:228-258。
type searchResult struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Poster        string   `json:"poster"`
	Year          string   `json:"year"`
	TypeName      string   `json:"type_name"`
	Remarks       string   `json:"vod_remarks"`
	Desc          string   `json:"desc"`
	Source        string   `json:"source"`
	SourceName    string   `json:"source_name"`
	Episodes      []string `json:"episodes"`
	EpisodeTitles []string `json:"episodes_titles"`
	DoubanID      int64    `json:"douban_id"`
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
	Title         string `json:"title"`
	SourceName    string `json:"source_name"`
	Cover         string `json:"cover"`
	Year          string `json:"year"`
	Index         int    `json:"index"`
	TotalEpisodes int    `json:"total_episodes"`
	PlayTime      int64  `json:"play_time"`
	TotalTime     int64  `json:"total_time"`
	SaveTime      int64  `json:"save_time"`
	SearchTitle   string `json:"search_title"`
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

type apiClient struct {
	base        string
	http        *http.Client
	mu          sync.RWMutex
	token       string
	refreshMu   sync.Mutex
	historyTail chan struct{} // reserved on the UI thread
	// onRenew 在续期拿到新 token 后调用，用来把新会话写回本地存储；可为 nil。
	onRenew func(string)
}

func newAPIClient(base, token string) *apiClient {
	return &apiClient{
		base:  strings.TrimRight(strings.TrimSpace(base), "/"),
		token: token,
		http:  newSiteHTTPClient(),
	}
}

func newSiteHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			previous := via[len(via)-1].URL
			if previous.Scheme == "https" && req.URL.Scheme == "http" {
				return errRedirectPlain
			}
			if !webScheme(req.URL.Scheme) || req.URL.User != nil || len(via) >= 10 {
				return errors.New("站点重定向地址无效")
			}
			if !sameOrigin(via[0].URL, req.URL) {
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
				if via[0].Method != http.MethodGet && via[0].Method != http.MethodHead {
					return errors.New("站点认证或写入请求重定向到了不同来源")
				}
			}
			return nil
		},
	}
}

func (c *apiClient) checkBase() error {
	base, err := url.Parse(c.base)
	if err != nil || base.Hostname() == "" || base.User != nil || !webScheme(base.Scheme) {
		return errors.New("请配置有效的 HTTP 或 HTTPS 站点")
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
	return out, nil
}

func (c *apiClient) streamSearch(ctx context.Context, query string, publish func([]searchResult)) ([]searchResult, error) {
	path := "/api/search/ws?q=" + url.QueryEscape(query)
	token := c.currentToken()
	open := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "text/event-stream")
		c.authorize(req)
		// The page context bounds the whole stream. Avoid the buffered client's shorter timeout.
		client := *c.http
		client.Timeout = 0
		return client.Do(req)
	}
	if err := c.checkBase(); err != nil {
		return nil, err
	}
	resp, err := open()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && token != "" {
		resp.Body.Close()
		if err := c.refreshAfter(ctx, token); err != nil {
			return nil, err
		}
		resp, err = open()
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return c.search(ctx, query)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &apiError{Status: resp.StatusCode, Message: "搜索服务不可用"}
	}
	var items []searchResult
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, maxAPIRead))
	scanner.Buffer(make([]byte, 64<<10), maxAPIRead)
	for scanner.Scan() {
		value, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event struct {
			Type    string
			Results []searchResult
		}
		if json.Unmarshal([]byte(value), &event) != nil {
			continue
		}
		switch event.Type {
		case "source_result":
			items = append(items, event.Results...)
			publish(event.Results)
		case "complete":
			return items, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return items, err
	}
	return items, io.ErrUnexpectedEOF
}

func (c *apiClient) search(ctx context.Context, query string) ([]searchResult, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/search?q="+url.QueryEscape(query), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Results []searchResult `json:"results"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("搜索响应格式无效：%w", err)
	}
	return out.Results, nil
}

// detail 取详情；fresh 为真时走播放页专用的 /api/source-detail 并带 fresh=1，
// 与网页和 nsh 的取集口径一致（apps/nsh-rust/src/episodes.rs:1-10）。
func (c *apiClient) detail(ctx context.Context, source, id string, fresh bool) (searchResult, error) {
	path := "/api/detail?source=" + url.QueryEscape(source) + "&id=" + url.QueryEscape(id)
	if fresh {
		path = "/api/source-detail?source=" + url.QueryEscape(source) +
			"&id=" + url.QueryEscape(id) + "&fresh=1"
	}
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return searchResult{}, err
	}
	var out searchResult
	if err := json.Unmarshal(data, &out); err != nil {
		return searchResult{}, fmt.Errorf("详情响应格式无效：%w", err)
	}
	if len(out.Episodes) == 0 {
		return searchResult{}, errors.New("该片源没有可播放的分集")
	}
	return out, nil
}

func (c *apiClient) savePlayRecord(ctx context.Context, source, id string, record playRecord) error {
	body := map[string]any{
		"key":    source + "+" + id,
		"record": record,
	}
	_, err := c.do(ctx, http.MethodPost, "/api/playrecords", body)
	return err
}

// do 发一次请求；遇到 401 且本地有 token 时，按 nsh 的做法先续期再重试一次
// （apps/nsh-rust/src/lib.rs:273、286-305）。
func (c *apiClient) do(ctx context.Context, method, path string, in any) ([]byte, error) {
	token := c.currentToken()
	data, err := c.doOnce(ctx, method, path, in)
	if err == nil {
		return data, nil
	}
	if !isUnauthorized(err) || token == "" || strings.HasPrefix(path, "/api/login") {
		return nil, err
	}
	if refreshErr := c.refreshAfter(ctx, token); refreshErr != nil {
		return nil, refreshErr
	}
	return c.doOnce(ctx, method, path, in)
}

func (c *apiClient) doOnce(ctx context.Context, method, path string, in any) ([]byte, error) {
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
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", appUserAgent)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.authorize(req)

	resp, err := c.http.Do(req)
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

func (c *apiClient) authorize(req *http.Request) {
	req.Header.Set("User-Agent", appUserAgent)
	if token := c.currentToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Cookie", "auth="+token)
	}
}

func (c *apiClient) refresh(ctx context.Context) error {
	return c.refreshAfter(ctx, c.currentToken())
}

func (c *apiClient) refreshAfter(ctx context.Context, rejected string) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if token := c.currentToken(); token != "" && token != rejected {
		return nil
	}
	if err := c.checkBase(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/auth/refresh", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", appUserAgent)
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
	c.setToken(out.Token)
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
