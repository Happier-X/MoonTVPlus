package main

import (
	"strings"
	"testing"
)

func TestReadSearchStream(t *testing.T) {
	input := "data: {\"type\":\"start\"}\n\n" +
		"data: {\"type\":\"source_result\",\"results\":[{\"id\":\"1\",\"source\":\"a\"}]}\n\n" +
		"data: {\"type\":\"source_error\"}\n\n" +
		"data: {\"type\":\"source_result\",\"results\":[{\"id\":\"2\",\"source\":\"b\"}]}\n\n"
	var sources []string
	consume := func(batch []searchResult) { sources = append(sources, batch[0].Source) }
	if err := readSearchStream(strings.NewReader(input+"data: {\"type\":\"complete\"}\n\n"), consume); err != nil {
		t.Fatal(err)
	}
	if strings.Join(sources, ",") != "a,b" {
		t.Fatalf("unexpected result batches: %v", sources)
	}
	if err := readSearchStream(strings.NewReader(input), func([]searchResult) {}); err == nil {
		t.Fatal("expected incomplete stream error")
	}
	if err := readSearchStream(strings.NewReader("data: {\"type\":\"source_error\"}\n\ndata: {\"type\":\"complete\"}\n"), consume); err == nil {
		t.Fatal("expected all-sources failure")
	}
}

func TestResolveRelativeVOD(t *testing.T) {
	client := newAPIClient("https://site.example", "token")
	detail := &searchResult{ProxyMode: true, Episodes: []string{"/api/proxy-m3u8?url=media"}}
	if got := client.vodURL(detail, 0); got != "https://site.example/api/proxy-m3u8?url=media" {
		t.Fatalf("unexpected site media URL: %s", got)
	}
	detail.ProxyMode = false
	detail.Episodes[0] = "//cdn.example/video.m3u8?auth=abc"
	if got := client.vodURL(detail, 0); got != "https://cdn.example/video.m3u8?auth=abc" {
		t.Fatalf("unexpected protocol-relative media URL: %s", got)
	}
}
