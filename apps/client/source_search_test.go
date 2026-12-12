package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSourceKeywordSearchPath(t *testing.T) {
	const endpoint = "/api/source-search"
	if got := sourceKeywordSearchPath(endpoint, "", "斗罗", 1); got != "" {
		t.Fatalf("missing source must not request: %q", got)
	}
	if got := sourceKeywordSearchPath(endpoint, "site", "   ", 1); got != "" {
		t.Fatalf("blank keyword must not request: %q", got)
	}
	if got := sourceKeywordSearchPath(endpoint, "site", "斗罗", 0); got != "" {
		t.Fatalf("invalid page must not request: %q", got)
	}
	if got := sourceKeywordSearchPath(endpoint, "one/two", " 斗罗 大陆 ", 3); got != "/api/source-search/search?keyword=%E6%96%97%E7%BD%97+%E5%A4%A7%E9%99%86&page=3&source=one%2Ftwo" {
		t.Fatalf("search path = %q", got)
	}
}

func TestSourceKeywordPageDecoding(t *testing.T) {
	var page sourceKeywordPage
	body := `{"results":[{"id":"7","title":"斗罗","source":"site","source_name":"站点","year":"unknown","episodes":["https://cdn.example/a.m3u8"]}],"total":42,"page":2,"pageCount":5}`
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 42 || page.Page != 2 || page.PageCount != 5 || len(page.Results) != 1 {
		t.Fatalf("page = %+v", page)
	}
	if page.Results[0].Source != "site" || page.Results[0].SourceName != "站点" || len(page.Results[0].Episodes) != 1 {
		t.Fatalf("result = %+v", page.Results[0])
	}
}

func TestSourceKeywordPager(t *testing.T) {
	cases := []struct {
		page, pageCount int
		previous, next  bool
	}{
		{1, 0, false, false},
		{1, 1, false, false},
		{1, 3, false, true},
		{2, 3, true, true},
		{3, 3, true, false},
		{2, 0, true, false},
	}
	for _, item := range cases {
		previous, next := sourceKeywordPager(item.page, item.pageCount)
		if previous != item.previous || next != item.next {
			t.Fatalf("pager(%d,%d) = (%v,%v), want (%v,%v)", item.page, item.pageCount, previous, next, item.previous, item.next)
		}
	}
}

func TestLatestRequestCancelsPrevious(t *testing.T) {
	session := &latestRequest{}
	first, firstCancel, firstToken := session.start(time.Minute)
	second, secondCancel, secondToken := session.start(time.Minute)
	defer secondCancel()
	if first.Err() == nil {
		t.Fatal("starting a second request must cancel the first context")
	}
	if session.current(firstToken) {
		t.Fatal("stale token must not be current")
	}
	if !session.current(secondToken) {
		t.Fatal("newest token must be current")
	}
	if second.Err() != nil {
		t.Fatal("newest context must stay alive")
	}
	firstCancel()
	session.stop()
	if second.Err() == nil {
		t.Fatal("stop must cancel the pending request")
	}
	if session.current(secondToken) {
		t.Fatal("a stopped session has no current request")
	}
}
