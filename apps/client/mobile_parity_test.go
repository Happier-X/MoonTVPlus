package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMobileMenuAccessAndBack(t *testing.T) {
	cfg := ui.NewSignal(androidHomeConfig{SiteName: "站点", StorageType: "redis"})
	a := &app{router: ui.NewRouter("/"), api: newAPIClient("https://site.example", ""), username: ui.NewSignal("用户"), notice: ui.NewSignal(""), mobileConfig: cfg}
	tt := ui.NewTester(func() { a.mobileBrowseShell("首页", func() { ui.Text("首页内容") }) }, 390, 844)
	defer tt.Close()
	if err := tt.Click("我的"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("登出") || tt.HasText("观看历史") || tt.Click("更多") != nil {
		t.Fatal(tt.Texts())
	}
	tt.Advance(time.Second)
	if !tt.HasText("我的收藏") || !tt.HasText("账号安全") || tt.HasText("管理面板") || tt.HasText("网络直播") || tt.HasText("高级推荐") {
		t.Fatal(tt.Texts())
	}
	c := cfg.Peek()
	c.ManageUsersRole = "admin"
	c.CanWatchWebLive = true
	c.AdvancedRecommendationEnabled = true
	c.WatchRoom.Enabled = true
	cfg.Set(c)
	tt.Advance(time.Second)
	if !tt.HasText("管理面板") || !tt.HasText("网络直播") || !tt.HasText("观影室") || tt.HasText("离线下载") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if tt.HasText("我的收藏") || a.router.Path() != "/" {
		t.Fatal("返回未关闭菜单")
	}
}

func TestPhoneWarningBack(t *testing.T) {
	a := &app{siteURL: ui.NewSignal("https://demo.example"), notice: ui.NewSignal(errSiteWarning.Error()), password: ui.NewSignal("test")}
	tt := ui.NewTester(a.siteWarning, 390, 844)
	defer tt.Close()
	if !tt.HasText("站点未启用访问控制") || a.password.Peek() != "" {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("返回站点设置"); err != nil || a.notice.Peek() != "" {
		t.Fatal(err)
	}
}

func TestPhoneQueueSheet(t *testing.T) {
	cfg := androidHomeConfig{EnableOfflineDownload: true, CanManageOfflineDownload: true, ManageUsersRole: "admin"}
	a := &app{mobileConfig: ui.NewSignal(cfg)}
	d := searchResult{ID: "id", Source: "test", Episodes: []string{"https://example.org/movie.mp4", "https://example.org/next.m3u8", "https://example.org/last.m3u8"}}
	tt := ui.NewTester(func() { a.phoneDownloadButton(d, 0, true) }, 390, 844)
	defer tt.Close()
	for _, label := range []string{"下载到站点", "第 2 集", "清空选择", "全选", "提交 2 集到站点"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	if !tt.HasText("创建任务") || tt.HasText("第 1 集") {
		t.Fatal(tt.Texts())
	}
}

func TestPhoneChatSheet(t *testing.T) {
	a := &app{chats: map[string][]chatLine{}, mobileConfig: ui.NewSignal(androidHomeConfig{AIEnabled: true, AIEnableHomepageEntry: true})}
	ok := true
	a.rememberChat("home", []chatLine{{Role: "user", Content: "问片"}, {Role: "assistant", Content: "**详情**", Tools: []chatTool{{Name: "tmdb_lookup", OK: &ok, Result: "资料"}}}})
	tt := ui.NewTester(func() { a.aiButton(nil, 0) }, 390, 844)
	defer tt.Close()
	for _, label := range []string{"AI 问片", "查看结果", "清空"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
		if label == "查看结果" && (!tt.HasText("资料") || !tt.HasText("TMDB 数据") || !tt.HasText("完成")) {
			t.Fatal(tt.Texts())
		}
	}
	if !tt.HasText("推荐一些高分电影") || len(a.chats) != 0 {
		t.Fatal(tt.Texts())
	}
}
func TestMobileLoginOptionsAndRoleSeparation(t *testing.T) {
	a := &app{busy: ui.NewSignal(false), siteURL: ui.NewSignal("http://example.invalid"), notice: ui.NewSignal("")}
	tt := ui.NewTester(a.loginMethods, 390, 844)
	defer tt.Close()
	if tt.HasText("Telegram 登录") || tt.HasText("注册账号") {
		t.Fatal("login methods exposed before discovery")
	}
	if err := tt.Click("查看本站注册与登录方式"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.notice.Peek(), "HTTPS") {
		t.Fatal("insecure discovery allowed")
	}
	c := androidHomeConfig{EnableOfflineDownload: true, CanManageOfflineDownload: true}
	if c.downloads() || c.canAdmin() {
		t.Fatal("empty role given admin features")
	}
	c.ManageUsersRole = "owner"
	if !c.downloads() {
		t.Fatal("owner cannot manage downloads")
	}
	c.CanManageOfflineDownload = false
	if c.downloads() {
		t.Fatal("ignored per-account permission")
	}
}
func TestMobileAggregatedSourceSheet(t *testing.T) {
	a := &app{router: ui.NewRouter("/search")}
	choices := []searchResult{{Title: "同名", Year: "2023", Source: "a", ID: "1"}, {Title: "同名", Year: "2023", Source: "b", ID: "2"}, {Title: "同名", Year: "2024", Source: "c", ID: "3"}}
	tt := ui.NewTester(func() { a.mobileResults(choices[:1], choices) }, 390, 844)
	defer tt.Close()
	if err := tt.Click("同名 2023 · 2 个片源"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasExactText("a") || !tt.HasExactText("b") || tt.HasExactText("c") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("b"); err != nil {
		t.Fatal(err)
	}
	if a.router.Location() != "/detail/b/2" {
		t.Fatal(a.router.Location())
	}
}

func TestMobileSubtitleFormatsAndSeeking(t *testing.T) {
	data := "WEBVTT\r\n\r\n00:01.000 --> 00:03.500 position:5%\r\n<i>第一行</i>\r\n第二行\r\n\r\n2\n00:00:04,010 --> 00:00:06,500\nSRT\n\nDialogue: 0,0:00:08.20,0:00:09.80,Default,,0,0,0,,{\\b1}字幕\\N测试"
	cues := parseSubtitles(data)
	for ms, want := range map[int64]string{999: "", 1000: "第一行\n第二行", 3500: "", 4010: "SRT", 8199: "", 8200: "字幕\n测试", 9800: ""} {
		if got := subtitleAt(cues, ms); got != want {
			t.Fatalf("%d got %q want %q", ms, got, want)
		}
	}
	if parseSubtitles("not a subtitle") != nil || subtitleTime("01:60") >= 0 {
		t.Fatal("invalid input")
	}
}

func TestMobileTelegramCookie(t *testing.T) {
	read := func(cookie, status string) (loginResult, error) {
		return telegramSession(&http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": []string{"auth=" + cookie + "; Path=/"}}, Body: io.NopCloser(strings.NewReader(`{"status":"` + status + `","username":"user"}`))})
	}
	result, err := read("%257B%2522username%2522%253A%2522user%2522%257D", "confirmed")
	if err != nil || !result.OK || result.Token != "%7B%22username%22%3A%22user%22%7D" {
		t.Fatal("cookie encoding")
	}
	for _, v := range []struct{ token, status string }{{"", "confirmed"}, {"%257B%0a", "confirmed"}, {"%257B%257D", "denied"}} {
		if _, err := read(v.token, v.status); err == nil {
			t.Fatal("accepted invalid login")
		}
	}
}

func TestMobileQRBoundary(t *testing.T) {
	const base = "https://site.example"
	if qrLoginToken(base, base+"/qr-login?token=a%2Bb") != "a+b" {
		t.Fatal("encoded token")
	}
	for _, raw := range []string{"http://site.example/qr-login?token=a", "https://site.example.evil/qr-login?token=a", "https://user@site.example/qr-login?token=a", base + "/qr-login?token=a&token=b", base + "/login?token=a", base + "/qr-login?token=a#other"} {
		if qrLoginToken(base, raw) != "" {
			t.Fatal("accepted unexpected login URL")
		}
	}
}

func TestMobileScriptResolution(t *testing.T) {
	c := newAPIClient("https://site.example", "session")
	calls := 0
	c.http = &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "site.example" || r.URL.Path != "/api/source-script/play" || r.URL.Query().Get("format") != "json" || r.URL.Query().Get("key") != "a+b" || r.Header.Get("Authorization") != "Bearer session" {
			t.Fatal("request contract")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"url":"https://cdn.example/index.m3u8","qualities":[{"name":"高","url":"https://cdn.example/h.m3u8"},{"name":"坏","url":"file:///test"}]}`))}, nil
	})}
	d := searchResult{Episodes: []string{"/api/source-script/play?key=a%2Bb", "https://other.example/api/source-script/play?key=b"}}
	if err := c.resolveScript(context.Background(), &d, 0); err != nil || len(d.qualities) != 1 || d.Episodes[0] != "https://cdn.example/index.m3u8" {
		t.Fatalf("resolve = %v", err)
	}
	if c.resolveScript(context.Background(), &d, 1) == nil || calls != 1 {
		t.Fatal("off-site request")
	}
}

func TestMobilePlaybackContracts(t *testing.T) {
	p := applyVideoSkip(settings{IntroSeconds: 1, OutroSeconds: 2}, &skipConfig{true, 18, -92})
	if p.IntroSeconds != 18 || p.OutroSeconds != 92 {
		t.Fatal("web skip convention")
	}
	p = applyVideoSkip(p, &skipConfig{})
	if p.IntroSeconds != 0 || p.OutroSeconds != 0 {
		t.Fatal("disabled override")
	}
	var r libraryEntry
	if json.Unmarshal([]byte(`{"is_duanju":true,"play_time":10.5,"index":3}`), &r) != nil || !r.IsShort || r.resumeSeconds() != 10 {
		t.Fatal("short progress")
	}
	rows := []timedComment{{1, "a"}, {4, "b"}, {5, "c"}, {12, "d"}}
	if commentsAt(rows, 5) != "b\nc" || commentsAt(rows, 10) != "" || commentsAt(rows, 1) != "a" {
		t.Fatal("comment window after seek")
	}
}

func TestMobileChatResponses(t *testing.T) {
	for _, stream := range []bool{true, false} {
		raw := `{"content":"推荐"}`
		if stream {
			raw = "data: {\"text\":\"推\"}\n\ndata: {\"type\":\"tool\"}\n\ndata: {\"text\":\"荐\"}\n\ndata: [DONE]\n"
		}
		got := ""
		if err := readAI(strings.NewReader(raw), stream, func(s chatEvent) { got += s.Text }); err != nil || got != "推荐" {
			t.Fatal(got, err)
		}
	}
}

func TestMobileRoomProtocol(t *testing.T) {
	if roomFrame("room:list", "1") != `421["room:list"]` {
		t.Fatal("ack")
	}
	for frame, want := range map[string]string{`431[[]]`: "list", `432[{"success":true}]`: "create", `433[{}]`: "join", `42["play:pause"]`: "play:pause", `42["chat:message",{}]`: "chat:message", `451-["x"]`: "", `42[]`: ""} {
		event, _ := roomPacket(frame)
		if event != want {
			t.Fatal(event, want)
		}
	}
}

func TestMobileCategoriesDataOnly(t *testing.T) {
	doc := []byte(`<head><script>window.RUNTIME_CONFIG = {"CUSTOM_CATEGORIES":[{"type":"tv","name":"分类","query":"热门"},{"type":"other","query":"bad"}]};</script></head>`)
	got := publicCategories(doc)
	if len(got) != 1 || got[0].Query != "热门" {
		t.Fatal(got)
	}
	if len(publicCategories([]byte(`<script>window.RUNTIME_CONFIG = sideEffect();</script>`))) != 0 {
		t.Fatal("accepted non JSON")
	}
}

func TestMobileChatToolHistory(t *testing.T) {
	raw := `data: {"type":"tool","name":"douban_lookup","status":"start","args":{"query":"电影"}}
data: {"type":"tool","name":"douban_lookup","status":"done","result":"完成","ok":true}
data: {"text":"推荐"}
data: {"type":"context_compressed","summary":"摘要"}
data: [DONE]
`
	line := chatLine{Role: "assistant"}
	err := readAI(strings.NewReader(raw), true, func(e chatEvent) { line.update(e); line.Content += e.Text })
	data, _ := json.Marshal(line)
	if err != nil || line.Content != "推荐" || len(line.Tools) != 1 || line.Tools[0].OK == nil || !*line.Tools[0].OK || line.Tools[0].Result != "完成" || !strings.Contains(string(data), `"toolCalls"`) || !strings.Contains(string(data), `"compressedSummaries":["摘要"]`) {
		t.Fatal(string(data), err)
	}
}
