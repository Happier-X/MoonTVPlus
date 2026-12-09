package main

// HTTPS-only 的地址校验：站点地址与播放直链都只接受 https://。
//
// 规则（与 apps/android-mygo/ACCEPTANCE.md 的验收口径一一对应）：
//  1. 站点地址只接受 https 的绝对地址；显式写了 http:// 或其它 scheme 一律拒绝，
//     **不改写 scheme、不降级、不在报错后发出任何请求**。
//     只有完全没写 scheme 的输入（如 "tv.example.com"）才按 https 补全。
//  2. 播放直链只接受 https:// 的绝对地址；http 直链给明确提示，不尝试放行。
//     站内相对地址、非 http(s) 地址也在这里被拒。
//  3. 拒绝时返回的中文文案直接作为界面提示，调用方拿到非空文案就必须停止，不再发起请求。
//
// 这两个函数是纯函数（不碰网络、不读全局状态、不写日志），
// 因此可以在没有设备、没有窗口的情况下用 `go test` 覆盖（见 urlcheck_test.go）。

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
	noticeSiteURLHTTP     = "预览版只支持 HTTPS 站点：请把地址改成 https:// 开头，或先为站点启用 HTTPS。http:// 地址不会被自动改写，也不会发出任何请求。"
	noticeSiteURLScheme   = "预览版只支持 HTTPS 站点：站点地址必须是 https:// 开头（当前填写的是其它协议）。"
	noticeSiteURLInvalid  = "站点地址无效：请填写完整域名，例如 https://tv.example.com"
	noticeSiteURLUserInfo = "站点地址不要带用户名或密码：请只填站点根地址，账号在下面的用户名/密码里填。"

	noticePlayMissing = "这一集没有播放地址"
	noticePlayHTTP    = "预览版只支持 HTTPS 播放地址：该分集返回的是 http:// 直链，请站点启用 HTTPS 或改用 https 片源。首版不会尝试播放，也不会把地址降级成 http。"
	noticePlayScheme  = "该分集的播放地址既不是 https:// 直链，也不是首版支持的格式（例如站内相对地址）。"
)

// normalizeSiteURL 把用户填的站点地址规整成 https 根地址；不合格时返回中文提示。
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
	switch parsed.Scheme {
	case "https":
		// 唯一放行的协议。
	case "http":
		return "", errors.New(noticeSiteURLHTTP)
	default:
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
	if err != nil || parsed.Host == "" || parsed.User != nil {
		// 站内相对地址、相对分片、纯字符串都落到这里；单独辨认 http:// 以便给出更准的提示。
		if strings.HasPrefix(strings.ToLower(value), "http://") {
			return noticePlayHTTP
		}
		return noticePlayScheme
	}

	switch parsed.Scheme {
	case "https":
		return ""
	case "http":
		return noticePlayHTTP
	default:
		return noticePlayScheme
	}
}

// isAllowedPlaybackURL 是给调用方和用例用的布尔入口：只有 https 绝对地址为真。
func isAllowedPlaybackURL(raw string) bool {
	return playbackURLProblem(raw) == ""
}
