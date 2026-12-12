package main

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

var bareHostPort = regexp.MustCompile(`(?i)^(?:localhost|[^:/?#]+\.[^:/?#]+):[0-9]+(?:[/?#]|$)`)
var explicitScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// Set to 1 by the Android preview build. Official builds default to HTTPS.
var previewLANHTTP string

func allowLANHTTP(host string) bool {
	return previewLANHTTP == "1" && privateHost(host)
}

// 提示文案集中在这里，方便验收时逐字核对界面文本。
const (
	noticeSiteURLMissing  = "请先填写站点地址"
	noticeSiteURLHTTP     = "HTTP 站点仅支持局域网 IP 地址，其他站点请使用 HTTPS。"
	noticeSiteURLScheme   = "请使用 HTTPS 或局域网 HTTP 站点地址。"
	noticeSiteURLInvalid  = "站点地址无效：请填写完整域名，例如 https://tv.example.com"
	noticeSiteURLUserInfo = "站点地址不要带用户名或密码：请只填站点根地址，账号在下面的用户名/密码里填。"

	noticePlayMissing = "这一集没有播放地址"
	noticePlayHTTP    = "明文视频仅支持局域网 IP 地址，其他片源请使用 HTTPS 或站点代理。"
	noticePlayScheme  = "该分集没有有效的 HTTP 或 HTTPS 播放地址。"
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
		// HTTPS works on both channels.
	case "http":
		if previewLANHTTP != "1" {
			return "", errors.New("站点地址必须以 https:// 开头，请先确认你的站点已启用 HTTPS。")
		}
		if !allowLANHTTP(parsed.Hostname()) {
			return "", errors.New(noticeSiteURLHTTP)
		}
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
		if allowLANHTTP(parsed.Hostname()) {
			return ""
		}
		return noticePlayHTTP
	default:
		return noticePlayScheme
	}
}

// isAllowedPlaybackURL 是给调用方和用例用的布尔入口：按当前构建渠道校验绝对地址。
func isAllowedPlaybackURL(raw string) bool {
	return playbackURLProblem(raw) == ""
}

func privateHost(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast()
}
