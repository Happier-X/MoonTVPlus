package main

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var bareHostPort = regexp.MustCompile(`(?i)^(?:localhost|[^:/?#]+\.[^:/?#]+):[0-9]+(?:[/?#]|$)`)
var explicitScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// 提示文案集中在这里，方便验收时逐字核对界面文本。
const (
	noticeSiteURLMissing  = "请先填写站点地址"
	noticeSiteURLScheme   = "站点地址须使用 HTTPS 或显式填写 HTTP。"
	noticeSiteURLInvalid  = "站点地址无效：请填写完整域名，例如 https://tv.example.com"
	noticeSiteURLUserInfo = "站点地址不要带用户名或密码：请只填站点根地址，账号在下面的用户名/密码里填。"

	noticePlayMissing = "这一集没有播放地址"
	noticePlayScheme  = "播放地址须为有效的 HTTP 或 HTTPS 地址。"
)

// normalizeSiteURL 把用户填的站点地址规整成 HTTP 或 HTTPS 根地址；不合格时返回中文提示。
// 第二个返回值是 error，文案就是 errors.New(notice...) 的内容，可直接显示给用户。
func normalizeSiteURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", errors.New(noticeSiteURLMissing)
	}

	if !strings.Contains(value, "://") {
		if explicitScheme.MatchString(value) && !bareHostPort.MatchString(value) {
			return "", errors.New(noticeSiteURLScheme)
		}
		value = "https://" + value
	}

	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || strings.ContainsAny(parsed.Host, " \t\n") {
		return "", errors.New(noticeSiteURLInvalid)
	}

	// url.Parse 已把 scheme 规范成小写，这里直接比较。
	if !webScheme(parsed.Scheme) {
		return "", errors.New(noticeSiteURLScheme)
	}

	if parsed.User != nil {
		// 地址里带账号密码会被写进 settings.json，且与下方的账号字段重复。
		return "", errors.New(noticeSiteURLUserInfo)
	}

	// 站点根地址不带查询串与片段；保留端口与子路径前缀（有些站点挂在子路径下）。
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

// playbackURLProblem 返回播放地址的问题描述；返回空字符串表示允许播放。
func playbackURLProblem(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return noticePlayMissing
	}

	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || !webScheme(parsed.Scheme) {
		return noticePlayScheme
	}
	return ""
}

func webScheme(scheme string) bool {
	return scheme == "https" || scheme == "http"
}

func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if u.Port() != "" {
			return u.Port()
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// isAllowedPlaybackURL 是给调用方和用例用的布尔入口：只有 HTTP 或 HTTPS 绝对地址为真。
func isAllowedPlaybackURL(raw string) bool {
	return playbackURLProblem(raw) == ""
}
