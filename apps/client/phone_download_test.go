package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhoneMovieStorage(t *testing.T) {
	root := t.TempDir()
	m := phoneMovie{Source: "test", ID: "2", Episode: 0, Title: "电影"}
	ts := make([]byte, 188*2)
	ts[0] = 71
	ts[188] = 71
	fetch := func(ctx context.Context, raw string) (*http.Response, error) {
		req, _ := http.NewRequest("GET", raw, nil)
		data := ts
		switch raw {
		case "https://cdn.example/master":
			data = []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=100\nvideo/stream")
		case "https://cdn.example/video/stream":
			data = []byte("#EXTM3U\n#EXTINF:2,\nfirst.ts?a=3\n/second.ts\n#EXT-X-ENDLIST")
		case "https://cdn.example/video/first.ts?a=3", "https://cdn.example/second.ts":
		default:
			t.Fatal(raw)
		}
		return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	}
	err := m.save(t.Context(), root, "https://cdn.example/master", fetch, func(int64) {})
	movies := phoneMovies(root)
	if err != nil || len(movies) != 1 || movies[0].Size != 752 {
		t.Fatal(err, movies)
	}
	stat, _ := os.Stat(filepath.Join(root, m.key()+".media"))
	if stat == nil || stat.Size() != 752 {
		t.Fatal(stat)
	}
	if err := m.save(t.Context(), root, "https://cdn.example/master", fetch, func(int64) {}); err == nil {
		t.Fatal("overwrote existing file")
	}
	m.Episode = 1
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.save(ctx, root, "https://cdn.example/master", fetch, func(int64) {}); err == nil {
		t.Fatal("ignored cancellation")
	}
	if entries, _ := os.ReadDir(root); len(entries) != 2 {
		t.Fatal(entries)
	}
}
func TestPhonePlaylistIsolation(t *testing.T) {
	u, _ := url.Parse("https://site.example/hls")
	for _, bad := range []string{"#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"key\"\na.ts\n#EXT-X-ENDLIST", "http://cdn.example/x.ts\n#EXT-X-ENDLIST", "live.ts", "file:///x\n#EXT-X-ENDLIST", "#EXT-X-MAP:URI=\"init\"\nfile.ts\n#EXT-X-ENDLIST"} {
		if _, err := parseMoviePlaylist(u, strings.NewReader("#EXTM3U\n"+bad)); err == nil {
			t.Fatal(bad)
		}
	}
	v := phoneMovie{Source: "cms", ID: "x", Episode: 1, Server: true}
	site := "https://site.example"
	raw := v.serverURL(site)
	if _, err := v.serverPart(site, raw); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(raw, "site.", "other.", 1), strings.Replace(raw, "cms", "other", 1), strings.Replace(raw, "playlist.m3u8", "../file", 1), strings.Replace(raw, "local?", "abc?", 1)} {
		if _, err := v.serverPart(site, bad); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestPlaylistIdentityKey(t *testing.T) {
	base, _ := url.Parse("https://site.example/f/playlist.m3u8")
	data := `#EXTM3U
#EXT-X-MEDIA-SEQUENCE:23
#EXT-X-KEY:METHOD=AES-128,URI="key?a=1,2"
seg.ts
#EXT-X-KEY:METHOD=AES-128,URI="second",IV=0x1a
next.ts
#EXT-X-KEY:METHOD=NONE
last.ts
#EXT-X-ENDLIST`
	v, err := parseMoviePlaylist(base, strings.NewReader(data))
	if err != nil || len(v.parts) != 3 {
		t.Fatal(v, err)
	}
	a, b, c := v.parts[0], v.parts[1], v.parts[2]
	if a.key != "https://site.example/f/key?a=1,2" || binary.BigEndian.Uint64(a.iv[8:]) != 23 || b.iv[15] != 26 || c.key != "" {
		t.Fatal(v)
	}
	key := []byte("0123456789abcdef")
	block, _ := aes.NewCipher(key)
	ts := make([]byte, 376)
	ts[0] = 0x47
	ts[188] = 0x47
	encrypted := append(bytes.Clone(ts), bytes.Repeat([]byte{8}, 8)...)
	cipher.NewCBCEncrypter(block, a.iv[:]).CryptBlocks(encrypted, encrypted)
	reader := partReader{block: block}
	var dst bytes.Buffer
	if _, err := reader.copyPart(&dst, bytes.NewReader(encrypted), a); err != nil || !bytes.Equal(ts, dst.Bytes()) {
		t.Fatal("segment mismatch", err)
	}
	for _, bad := range []string{`METHOD=AES-128,URI="http://test/key"`, `METHOD=AES-128,URI="key",KEYFORMAT="other"`, `METHOD=AES-128,URI="key",IV=0xzz`} {
		if _, err := parsePlaylistKey(base, bad); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestPhoneMovieCheckpoints(t *testing.T) {
	dir := t.TempDir()
	m := phoneMovie{ID: "1", Source: "test", Size: 1}
	data, _ := json.Marshal(m)
	for ext, b := range map[string][]byte{".json": data, ".media": {1}} {
		if err := os.WriteFile(filepath.Join(dir, m.key()+ext), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save := m.checkpoint(dir)
	save(videoState{Ready: true, PositionMS: 25299, DurationMS: 60000})
	save(videoState{Checkpoint: true})
	if got := phoneMovies(dir)[0].Resume; got != 25 {
		t.Fatal(got)
	}
	save(videoState{Ready: true, PositionMS: 21400, DurationMS: 60000, Checkpoint: true})
	if got := phoneMovies(dir)[0].Resume; got != 21 {
		t.Fatal(got)
	}
	save(videoState{Ready: true, Ended: true, DurationMS: 60000})
	if got := phoneMovies(dir)[0].Resume; got != 0 {
		t.Fatal(got)
	}
}

func TestQueueSiteEpisodes(t *testing.T) {
	c := newAPIClient("https://demo.example", "")
	d := searchResult{Source: "test", ID: "1", Title: "电影", Episodes: []string{"https://cdn.example/a.mp4", "https://cdn.example/a.M3U8"}}
	sent := 0
	c.http.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		var v struct {
			EpisodeIndex   int
			M3U8URL, Title string
			Metadata       struct{ TotalEpisodes int }
		}
		if r.Method != "POST" || r.URL.Path != offlinePath || json.NewDecoder(r.Body).Decode(&v) != nil || v.EpisodeIndex != 1 || v.M3U8URL != d.Episodes[1] || v.Title != "电影_第2集" || v.Metadata.TotalEpisodes != 2 {
			t.Fatal(v)
		}
		sent++
		body := `{"task":{"id":"test"}}`
		if sent > 1 {
			body = `{}`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, i := range []int{-1, 0, 2} {
		if c.queueEpisode(t.Context(), d, i) == nil {
			t.Fatal(i)
		}
	}
	if err := c.queueEpisode(t.Context(), d, 1); err != nil {
		t.Fatal(err)
	}
	if c.queueEpisode(t.Context(), d, 1) == nil || sent != 2 {
		t.Fatal("accepted missing task ID")
	}
}
