package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type phoneMovie struct {
	Title, Source, ID string
	Episode           int
	Size, Saved       int64
	Resume            int64 `json:"-"`
	Server, Special   bool
}

func phoneKey(parts ...any) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (m phoneMovie) key() string { return phoneKey(m.Source, m.ID, m.Episode, m.Server) }
func (a *app) phoneDir() string {
	d, ok := a.store.(*deviceStore)
	if !ok || d.dir == "" {
		return ""
	}
	return filepath.Join(d.dir, "downloads", phoneKey(a.api.base, a.username.Peek()))
}

func phoneMovies(dir string) []phoneMovie {
	if dir == "" {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	var out []phoneMovie
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		var v phoneMovie
		if err != nil || json.Unmarshal(b, &v) != nil || e.Name() != v.key()+".json" {
			continue
		}
		stat, err := os.Lstat(filepath.Join(dir, v.key()+".media"))
		if err == nil && stat.Mode().IsRegular() && stat.Size() == v.Size && v.Size > 0 {
			if b, err := os.ReadFile(filepath.Join(dir, v.key()+".position")); err == nil {
				if sec, err := strconv.ParseInt(string(b), 10, 64); err == nil && sec > 0 {
					v.Resume = sec
				}
			}
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b phoneMovie) int { return cmp.Compare(b.Saved, a.Saved) })
	return out
}

// Store local checkpoints separately. An interrupted write can only lose
// the resume point and never invalidate the downloaded movie's metadata.
func (m phoneMovie) checkpoint(dir string) func(videoState) {
	path := filepath.Join(dir, m.key()+".position")
	last := m.Resume
	return func(v videoState) {
		if !v.Ready || v.Live || v.DurationMS <= 0 {
			return
		}
		sec := max(int64(0), v.PositionMS/1000)
		if v.Ended || v.PositionMS >= v.DurationMS {
			sec = 0
		}
		if sec == last || (!v.Checkpoint && !v.Ended && sec-last < 15 && last-sec < 15) {
			return
		}
		if sec == 0 {
			os.Remove(path)
		} else {
			_ = os.WriteFile(path, []byte(strconv.FormatInt(sec, 10)), 0600)
		}
		last = sec
	}
}

func (m phoneMovie) serverURL(base string) string {
	return base + offlinePath + "/local?" + url.Values{"source": {m.Source}, "videoId": {m.ID}, "episodeIndex": {strconv.Itoa(m.Episode)}, "file": {"playlist.m3u8"}}.Encode()
}

var serverMediaFile = regexp.MustCompile(`^(playlist\.m3u8|key\.key|segment_[0-9]+\.ts)$`)

func (m phoneMovie) serverPart(base, raw string) (string, error) {
	site, err := url.Parse(base)
	u, e := url.Parse(raw)
	if err != nil || e != nil || u.User != nil || site.Scheme != "https" || u.Scheme != "https" || u.Host != site.Host || u.Path != site.Path+offlinePath+"/local" || u.Fragment != "" {
		return "", errors.New("离线文件来源不符")
	}
	q := u.Query()
	if q.Get("source") != m.Source || q.Get("videoId") != m.ID || q.Get("episodeIndex") != strconv.Itoa(m.Episode) || !serverMediaFile.MatchString(q.Get("file")) {
		return "", errors.New("离线任务不匹配")
	}
	return offlinePath + "/local?" + url.Values{"source": {m.Source}, "videoId": {m.ID}, "episodeIndex": {strconv.Itoa(m.Episode)}, "file": {q.Get("file")}}.Encode(), nil
}

type movieFetch func(context.Context, string) (*http.Response, error)

func (m phoneMovie) fetcher(c *apiClient) movieFetch {
	// Never forward the site session to an upstream CDN or another task.
	direct := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("不允许的媒体跳转")
		}
		return nil
	}}
	return func(ctx context.Context, raw string) (*http.Response, error) {
		if m.Server {
			path, err := m.serverPart(c.base, raw)
			if err != nil {
				return nil, err
			}
			return c.open(ctx, "GET", path, "*/*", nil)
		}
		if mediaURLProblem(raw, c.base) != "" {
			return nil, errors.New("仅可下载 HTTPS 原始片源")
		}
		req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
		if err != nil {
			return nil, err
		}
		return direct.Do(req)
	}
}

type moviePlaylist struct {
	variant string
	parts   []hlsPart
}

func parseMoviePlaylist(base *url.URL, r io.Reader) (moviePlaylist, error) {
	var out moviePlaylist
	var key playlistKey
	var seq uint64
	master, end, header := false, false, false
	scanner := bufio.NewScanner(io.LimitReader(r, 4<<20))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "#EXTM3U":
			header = true
		case line == "#EXT-X-ENDLIST":
			end = true
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			master = true
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			n, err := strconv.ParseUint(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
			if err != nil {
				return out, errors.New("播放列表序号无效")
			}
			seq = n
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			k, err := parsePlaylistKey(base, strings.TrimPrefix(line, "#EXT-X-KEY:"))
			if err != nil {
				return out, err
			}
			key = k
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE:"), strings.HasPrefix(line, "#EXT-X-MAP:"), strings.HasPrefix(line, "#EXT-X-MEDIA:TYPE=AUDIO"):
			return out, errors.New("该播放列表含分轨或分段范围，暂不支持本机合并")
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		default:
			u, err := base.Parse(line)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !header {
				return out, errors.New("播放列表地址无效")
			}
			if master {
				out.variant = u.String()
				return out, nil
			}
			out.parts = append(out.parts, key.part(u.String(), seq))
			seq++
		}
	}
	if scanner.Err() != nil || len(out.parts) == 0 || !end {
		return out, errors.New("需要完整的点播播放列表")
	}
	return out, nil
}
func writePhoneMovie(ctx context.Context, raw string, fetch movieFetch, out io.Writer, progress func(int64)) (int64, error) {
	var total int64
	var parts []hlsPart
	for depth := 0; depth < 4; depth++ {
		resp, err := fetch(ctx, raw)
		if err != nil {
			return total, errors.New("媒体读取失败")
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return total, fmt.Errorf("媒体请求失败 HTTP %d", resp.StatusCode)
		}
		r := bufio.NewReader(resp.Body)
		head, _ := r.Peek(12)
		if !strings.HasPrefix(string(head), "#EXTM3U") {
			defer resp.Body.Close()
			if !mediaHeader(head) {
				return total, errors.New("无法识别的媒体文件")
			}
			return io.Copy(&phoneWriter{out: out, progress: progress}, r)
		}
		playlist, err := parseMoviePlaylist(resp.Request.URL, r)
		resp.Body.Close()
		if err != nil {
			return total, err
		}
		if playlist.variant != "" {
			raw = playlist.variant
			continue
		}
		parts = playlist.parts
		break
	}
	if len(parts) == 0 {
		return 0, errors.New("播放列表嵌套过多")
	}
	var reader partReader
	for _, part := range parts {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if err := reader.prepare(ctx, fetch, part.key); err != nil {
			return total, err
		}
		resp, err := fetch(ctx, part.raw)
		if err != nil {
			return total, errors.New("分片下载失败")
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return total, errors.New("分片下载失败")
		}
		n, err := reader.copyPart(out, resp.Body, part)
		resp.Body.Close()
		if err != nil {
			return total, err
		}
		total += n
		progress(total)
	}
	return total, nil
}
func mediaHeader(p []byte) bool {
	return len(p) >= 12 && (string(p[4:8]) == "ftyp" || string(p[:4]) == "\x1a\x45\xdf\xa3" || p[0] == 0x47 && p[1]&0x80 == 0)
}

type phoneWriter struct {
	out      io.Writer
	n, next  int64
	progress func(int64)
}

func (w *phoneWriter) Write(b []byte) (int, error) {
	n, e := w.out.Write(b)
	w.n += int64(n)
	if w.n >= w.next {
		w.progress(w.n)
		w.next = w.n + 1<<20
	}
	return n, e
}

var activePhoneFiles sync.Map

func (m phoneMovie) save(ctx context.Context, dir, raw string, fetch movieFetch, progress func(int64)) error {
	if dir == "" {
		return errors.New("无法访问应用存储")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errors.New("无法创建下载目录")
	}
	name := filepath.Join(dir, m.key())
	if _, busy := activePhoneFiles.LoadOrStore(name, true); busy {
		return errors.New("此集正在下载")
	}
	defer activePhoneFiles.Delete(name)
	if _, err := os.Stat(name + ".json"); err == nil {
		return errors.New("本机已保存此集")
	}
	f, err := os.OpenFile(name+".part", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return errors.New("无法写入本机存储")
	}
	defer os.Remove(f.Name())
	size, err := writePhoneMovie(ctx, raw, fetch, f, progress)
	closed := f.Close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if closed != nil || size == 0 {
		return errors.New("保存媒体失败")
	}
	m.Size, m.Saved = size, time.Now().UnixMilli()
	b, _ := json.Marshal(m)
	if err := os.Rename(f.Name(), name+".media"); err != nil {
		return errors.New("保存媒体失败")
	}
	os.Remove(name + ".position")
	if err := os.WriteFile(name+".json", b, 0600); err != nil {
		os.Remove(name + ".media")
		os.Remove(name + ".json")
		return errors.New("写入记录失败")
	}
	return nil
}
