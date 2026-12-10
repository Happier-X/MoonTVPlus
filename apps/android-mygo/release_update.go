package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	releaseRepo        = "/Happier-X/MoonTVPlus"
	releaseWeb         = "https://github.com" + releaseRepo + "/releases"
	releaseAPI         = "https://api.github.com/repos" + releaseRepo + "/releases"
	updateHost         = "tv.370125.xyz"
	websiteManifestURL = "https://" + updateHost + "/downloads/latest.json"
	websiteAPKName     = "moontvplus-phone-latest.apk"
	websiteAPKURL      = "https://" + updateHost + "/downloads/" + websiteAPKName
	probeBytes         = 256 * 1024
	maxAPKSize         = 256 * 1024 * 1024
)

// The empty entry is GitHub direct. Each mirror prepends its base URL (with
// trailing slash) to the complete https://github.com/... release asset URL.
// Before adding a mirror, compare its 206 response and 256 KiB digest with GitHub.
var releaseSources = [...]string{
	"",
	"https://gh-proxy.com/",
	"https://ghfast.top/",
	"https://gh-proxy.org/",
	"https://ghproxy.net/",
	"https://ghfile.geekertao.top/",
}

type releaseManifest struct {
	Version      string
	VersionCode  int64
	Size         int64
	SHA256       string
	PrefixSHA256 string
	fromWebsite  bool
}

func (m releaseManifest) apkName() string {
	return "moontvplus-phone-" + m.Version + "-release-signed.apk"
}

func (m releaseManifest) assetURL(name string) string {
	return releaseWeb + "/download/client-v" + m.Version + "/" + name
}

var (
	clientTag      = regexp.MustCompile("^client-v([0-9]+[.][0-9]+[.][0-9]+)$")
	releaseCode    = regexp.MustCompile("(?i)versionCode[[:space:]:=]*([0-9]+)")
	sha256Hex      = regexp.MustCompile("^[a-f0-9]{64}$")
	releaseSection = regexp.MustCompile("(?s)<section id=\"release-(client-v[0-9.]+)\"[^>]*>(.*?)</section>")
	htmlTags       = regexp.MustCompile("<[^>]*>")
)

func (m releaseManifest) valid() bool {
	return clientTag.MatchString("client-v"+m.Version) && m.VersionCode > 0 &&
		m.Size > probeBytes && m.Size <= maxAPKSize && sha256Hex.MatchString(m.SHA256) &&
		(m.PrefixSHA256 == "" || sha256Hex.MatchString(m.PrefixSHA256))
}

var blockedUpdateNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

func publicUpdateIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!slices.ContainsFunc(blockedUpdateNetworks, func(network netip.Prefix) bool { return network.Contains(ip) })
}

func updateURLAllowed(u *url.URL) bool {
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" &&
		(u.Port() == "" || u.Port() == "443")
}

func githubUpdateHost(host string) bool {
	switch host {
	case "github.com", "api.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	default:
		return false
	}
}

func updateClient(allowHost func(string) bool) *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	transport := &http.Transport{
		DisableCompression:    true,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			// Dial only addresses from the checked DNS response.
			if len(ips) == 0 ||
				slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !publicUpdateIP(ip) }) {
				return nil, errors.New("下载地址解析到非公网 IP")
			}
			for _, ip := range ips {
				var connection net.Conn
				connection, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return connection, nil
				}
				if ctx.Err() != nil {
					break
				}
			}
			return nil, err
		},
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 || !updateURLAllowed(req.URL) || strings.Contains(req.Response.Header.Get("Location"), "#") ||
				(allowHost != nil && !allowHost(req.URL.Hostname())) {
				return errors.New("更新地址跳转被拒绝")
			}
			return nil
		},
	}
}

func updateGET(ctx context.Context, client *http.Client, address, requestRange string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	if !updateURLAllowed(req.URL) || strings.Contains(address, "#") {
		return nil, errors.New("更新地址无效")
	}
	req.Header.Set("User-Agent", "MoonTVPlus Android Updater")
	req.Header.Set("Accept-Encoding", "identity")
	if req.URL.Hostname() == "api.github.com" {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	if requestRange != "" {
		req.Header.Set("Range", requestRange)
	}
	return client.Do(req)
}

func releaseMetadata(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, int, error) {
	data, status, _, err := releaseMetadataWithHeaders(ctx, client, address, limit)
	return data, status, err
}

func releaseMetadataWithHeaders(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, int, http.Header, error) {
	res, err := updateGET(ctx, client, address, "")
	if err != nil {
		return nil, 0, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, res.StatusCode, res.Header, fmt.Errorf("发行信息请求失败（HTTP %d）", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, res.StatusCode, res.Header, errors.New("发行信息过大")
	}
	return data, res.StatusCode, res.Header, err
}

type githubRelease struct {
	Tag        string `json:"tag_name"`
	Body       string
	Draft      *bool
	Prerelease *bool
	Assets     []struct {
		Name, Digest string
		Size         int64
	}
}

func buildCode(notes string) int64 {
	match := releaseCode.FindStringSubmatch(notes)
	if match == nil {
		return 0
	}
	code, _ := strconv.ParseInt(match[1], 10, 64)
	return code
}

func loadReleaseSidecar(ctx context.Context, client *http.Client, version string) (releaseManifest, int, error) {
	key := releaseManifest{Version: version}
	data, status, err := releaseMetadata(ctx, client, key.assetURL(key.apkName()+".json"), 16*1024)
	if err != nil {
		return releaseManifest{}, status, err
	}
	var m releaseManifest
	if json.Unmarshal(data, &m) != nil || m.Version != version || !m.valid() || m.PrefixSHA256 == "" {
		return releaseManifest{}, status, errUpdateManifest
	}
	return m, status, nil
}

func apiReleaseManifest(ctx context.Context, client *http.Client, release githubRelease, best int64) (releaseManifest, error) {
	match := clientTag.FindStringSubmatch(release.Tag)
	if match == nil || release.Draft == nil || *release.Draft || release.Prerelease == nil || *release.Prerelease {
		return releaseManifest{}, nil
	}
	m := releaseManifest{Version: match[1], VersionCode: buildCode(release.Body)}
	if m.VersionCode > 0 && m.VersionCode <= best {
		return releaseManifest{}, nil
	}
	var hasSidecar bool
	for _, asset := range release.Assets {
		switch asset.Name {
		case m.apkName() + ".json":
			hasSidecar = true
		case m.apkName():
			m.Size = asset.Size
			m.SHA256, _ = strings.CutPrefix(asset.Digest, "sha256:")
		}
	}
	if hasSidecar {
		sidecar, _, err := loadReleaseSidecar(ctx, client, m.Version)
		if err != nil {
			return releaseManifest{}, err
		}
		if sidecar.Size != m.Size || (m.SHA256 != "" && sidecar.SHA256 != m.SHA256) ||
			(m.VersionCode != 0 && sidecar.VersionCode != m.VersionCode) {
			return releaseManifest{}, errUpdateManifest
		}
		return sidecar, nil
	}
	if !m.valid() {
		return releaseManifest{}, nil
	}
	return m, nil
}

var (
	errUpdateManifest = errors.New("更新清单无效")
	errUpdateStale    = errors.New("发行渠道尚未同步到已安装版本")
)

func newerRelease(m releaseManifest, installed int64) (releaseManifest, error) {
	switch {
	case !m.valid():
		return releaseManifest{}, errUpdateManifest
	case m.VersionCode < installed:
		return releaseManifest{}, errUpdateStale
	case m.VersionCode == installed:
		return releaseManifest{fromWebsite: m.fromWebsite}, nil
	default:
		return m, nil
	}
}

func githubAPIUpdate(ctx context.Context, client *http.Client, installed int64) (releaseManifest, error) {
	// Repository-wide Latest can be a server release or an older client.
	// Look further when a page contains no usable Android release. Build the
	// next URL locally so the Link header cannot change the request host.
	var best releaseManifest
	for page := 1; page <= 4; page++ {
		address := fmt.Sprintf("%s?per_page=20&page=%d", releaseAPI, page)
		data, _, headers, err := releaseMetadataWithHeaders(ctx, client, address, 4<<20)
		if err != nil {
			return releaseManifest{}, err
		}
		var releases []githubRelease
		if json.Unmarshal(data, &releases) != nil {
			return releaseManifest{}, errUpdateManifest
		}
		for _, release := range releases {
			m, err := apiReleaseManifest(ctx, client, release, best.VersionCode)
			if err != nil {
				return releaseManifest{}, err
			}
			if m.VersionCode > best.VersionCode {
				best = m
			}
		}
		if best.VersionCode > installed {
			return newerRelease(best, installed)
		}
		if !strings.Contains(strings.Join(headers.Values("Link"), ","), `rel="next"`) {
			return newerRelease(best, installed)
		}
	}
	if best.VersionCode == installed {
		return newerRelease(best, installed)
	}
	return releaseManifest{}, errUpdateManifest
}

func githubWebUpdate(ctx context.Context, client *http.Client, installed int64) (releaseManifest, error) {
	index, _, err := releaseMetadata(ctx, client, releaseWeb, 4<<20)
	if err != nil {
		return releaseManifest{}, err
	}
	var best releaseManifest
	for _, section := range releaseSection.FindAllStringSubmatch(string(index), -1) {
		// Anonymous pages omit drafts and place the prerelease badge before the notes.
		header, _, found := strings.Cut(section[2], "markdown-body")
		if !found || strings.Contains(strings.ToLower(html.UnescapeString(htmlTags.ReplaceAllString(header, " "))), "pre-release") {
			continue
		}
		match := clientTag.FindStringSubmatch(section[1])
		if match == nil {
			continue
		}
		code := buildCode(html.UnescapeString(htmlTags.ReplaceAllString(section[2], " ")))
		if code > 0 && code <= best.VersionCode {
			continue
		}
		m, status, err := loadReleaseSidecar(ctx, client, match[1])
		if status == http.StatusNotFound && code > 0 {
			m, err = legacyWebManifest(ctx, client, match[1], code)
		}
		if err != nil {
			return releaseManifest{}, err
		}
		if m.VersionCode > best.VersionCode {
			best = m
		}
	}
	return newerRelease(best, installed)
}

func websiteUpdate(ctx context.Context, client *http.Client, installed int64) (releaseManifest, error) {
	data, _, err := releaseMetadata(ctx, client, websiteManifestURL, 64*1024)
	if err != nil {
		return releaseManifest{}, err
	}
	var feed struct {
		Version     string
		VersionCode int64
		APK         struct {
			Name, URL, SHA256 string
			Size              int64
		}
	}
	if json.Unmarshal(data, &feed) != nil || feed.APK.Name != websiteAPKName || feed.APK.URL != websiteAPKURL {
		return releaseManifest{}, errUpdateManifest
	}
	return newerRelease(releaseManifest{
		Version: feed.Version, VersionCode: feed.VersionCode, Size: feed.APK.Size,
		SHA256: feed.APK.SHA256, fromWebsite: true,
	}, installed)
}

func legacyWebManifest(ctx context.Context, client *http.Client, version string, code int64) (releaseManifest, error) {
	m := releaseManifest{Version: version, VersionCode: code}
	var err error
	for _, name := range []string{"SHA256SUMS", "SHA256SUMS.txt"} {
		var data []byte
		var status int
		data, status, err = releaseMetadata(ctx, client, m.assetURL(name), 16*1024)
		if status == http.StatusNotFound {
			continue
		}
		if err != nil {
			return m, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == m.apkName() {
				m.SHA256 = strings.ToLower(fields[0])
			}
		}
		break
	}
	if !sha256Hex.MatchString(m.SHA256) {
		return m, errors.New("发行缺少 APK 摘要")
	}
	sample, size, err := probeRelease(ctx, client, m.assetURL(m.apkName()), 0)
	if err != nil {
		return m, err
	}
	m.PrefixSHA256, m.Size = sample, size
	if !m.valid() {
		return m, errors.New("发行校验清单无效")
	}
	return m, nil
}

func websiteDownloadHost(host string) bool {
	return host == updateHost || githubUpdateHost(host)
}

func checkReleaseUpdate(ctx context.Context, installed int64) (releaseManifest, error) {
	return checkReleaseSources(ctx, updateClient(githubUpdateHost), updateClient(func(host string) bool {
		return host == updateHost
	}), installed)
}

func checkReleaseSources(ctx context.Context, github, website *http.Client, installed int64) (releaseManifest, error) {
	api, cancel := context.WithTimeout(ctx, 8*time.Second)
	m, apiErr := githubAPIUpdate(api, github, installed)
	cancel()
	if apiErr == nil {
		return m, nil
	}

	web, cancel := context.WithTimeout(ctx, 8*time.Second)
	m, webErr := githubWebUpdate(web, github, installed)
	cancel()
	if webErr == nil {
		return m, nil
	}

	site, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	m, siteErr := websiteUpdate(site, website, installed)
	if siteErr == nil {
		return m, nil
	}
	return releaseManifest{}, errors.Join(apiErr, webErr, siteErr)
}

func probeRelease(ctx context.Context, client *http.Client, address string, size int64) (string, int64, error) {
	const span = "0-262143"
	res, err := updateGET(ctx, client, address, "bytes="+span)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	total, ok := strings.CutPrefix(res.Header.Get("Content-Range"), "bytes "+span+"/")
	length, parseErr := strconv.ParseInt(total, 10, 64)
	if res.StatusCode != http.StatusPartialContent || res.ContentLength != probeBytes ||
		!ok || parseErr != nil || length <= probeBytes || length > maxAPKSize || (size > 0 && size != length) {
		return "", 0, errors.New("测速响应长度无效")
	}
	digest := sha256.New()
	if count, err := io.Copy(digest, io.LimitReader(res.Body, probeBytes+1)); err != nil || count != probeBytes {
		return "", 0, errors.New("测速数据不完整")
	}
	return hex.EncodeToString(digest.Sum(nil)), length, nil
}

type releaseProbe struct {
	index   int
	address string
	digest  string
	elapsed time.Duration
}

func rankReleaseSources(ctx context.Context, client *http.Client, m releaseManifest) []releaseProbe {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	direct := updateClient(githubUpdateHost)
	results := make(chan releaseProbe, len(releaseSources))
	for i, prefix := range releaseSources {
		go func() {
			address := prefix + m.assetURL(m.apkName())
			probeClient := client
			if i == 0 {
				probeClient = direct
			}
			start := time.Now()
			digest, _, _ := probeRelease(ctx, probeClient, address, m.Size)
			results <- releaseProbe{i, address, digest, time.Since(start)}
		}()
	}
	var ranked []releaseProbe
	expected := m.PrefixSHA256
collect:
	for range releaseSources {
		select {
		case r := <-results:
			if r.digest != "" {
				ranked = append(ranked, r)
				if r.index == 0 && expected == "" {
					expected = r.digest
				}
			}
		case <-ctx.Done():
			break collect
		}
	}
	// For older releases, GitHub direct supplies the trusted sample. Without
	// an official sample there is no way to validate a mirror's probe.
	if expected == "" && !m.fromWebsite {
		return nil
	}
	if expected != "" {
		ranked = slices.DeleteFunc(ranked, func(r releaseProbe) bool {
			return r.digest != expected
		})
	}
	slices.SortStableFunc(ranked, func(a, b releaseProbe) int {
		if a.elapsed != b.elapsed {
			return cmp.Compare(a.elapsed, b.elapsed)
		}
		return a.index - b.index
	})
	if m.fromWebsite {
		// The website pins the complete digest, but may not support byte ranges.
		ranked = append([]releaseProbe{{index: len(releaseSources), address: websiteAPKURL}}, ranked...)
	}
	return ranked
}

func fetchReleaseAPK(ctx context.Context, client *http.Client, m releaseManifest, source releaseProbe, file *os.File, progress func(string, int64)) error {
	u, err := url.Parse(source.address)
	if err != nil {
		return err
	}
	host := u.Hostname()
	progress(host, 0)
	res, err := updateGET(ctx, client, source.address, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || (res.ContentLength >= 0 && res.ContentLength != m.Size) {
		return errors.New("安装包响应长度无效")
	}
	head := make([]byte, probeBytes)
	if _, err := io.ReadFull(res.Body, head); err != nil {
		return err
	}
	sum := sha256.Sum256(head)
	if source.digest != "" && hex.EncodeToString(sum[:]) != source.digest {
		return errors.New("安装包与测速数据不一致")
	}
	digest := sha256.New()
	out := io.MultiWriter(file, digest)
	if _, err := out.Write(head); err != nil {
		return err
	}
	var last time.Time
	total := int64(probeBytes)
	buffer := make([]byte, 64*1024)
	body := io.LimitReader(res.Body, m.Size-total+1)
	for {
		n, readErr := body.Read(buffer)
		if n > 0 {
			total += int64(n)
			if total > m.Size {
				return errors.New("安装包大于预期长度")
			}
			if _, err := out.Write(buffer[:n]); err != nil {
				return err
			}
			if time.Since(last) >= 250*time.Millisecond {
				progress(host, total)
				last = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if total != m.Size || hex.EncodeToString(digest.Sum(nil)) != m.SHA256 {
		return errors.New("安装包长度或 SHA-256 校验失败")
	}
	progress(host, total)
	return nil
}
