package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestShortDramaInitialCategory(t *testing.T) {
	var catalog shortDramaCatalog
	if err := json.Unmarshal([]byte(`{"data":[{"id":"first"},{"id":"preferred"}],"defaultCategory":{"id":"preferred"}}`), &catalog); err != nil {
		t.Fatal(err)
	}
	if got := catalog.initialCategory(); got != "preferred" {
		t.Fatalf("default category = %q", got)
	}
	catalog.DefaultCategory.ID = "unknown"
	if got := catalog.initialCategory(); got != "first" {
		t.Fatalf("fallback category = %q", got)
	}
	catalog.Data = nil
	if got := catalog.initialCategory(); got != "" {
		t.Fatalf("empty category = %q", got)
	}
}

func TestCatalogVideoPathRequiresShortDramaCategory(t *testing.T) {
	const short = "/api/duanju"
	if got := catalogVideoPath(short, "fixture", "", 1, true); got != "" {
		t.Fatalf("unexpected request %q", got)
	}
	if got := catalogVideoPath(short, "fixture", "category/2", 2, true); got != "/api/duanju/videos?categoryId=category%2F2&page=2&source=fixture" {
		t.Fatalf("short drama path = %q", got)
	}
	if got := catalogVideoPath("/api/advanced-recommendation", "fixture", "", 2, false); got != "/api/advanced-recommendation/videos?page=2&source=fixture" {
		t.Fatalf("advanced path = %q", got)
	}
}

func TestBangumiRecommendationsUseLocalWeekday(t *testing.T) {
	var days []bangumiDay
	input := `[{"weekday":{"en":"Thu"},"items":[{"name":"Original","name_cn":"今日新番","air_date":"2026-12-10","images":{"medium":"https://example.com/cover.jpg"},"rating":{"score":8.7}},{"name":"Without cover","images":null}]},{"weekday":{"en":"Fri"},"items":[{"name":"Tomorrow","images":{}}]}]`
	if err := json.Unmarshal([]byte(input), &days); err != nil {
		t.Fatal(err)
	}
	got := bangumiRecommendations(days, time.Thursday)
	want := recommendation{Title: "今日新番", Poster: "https://example.com/cover.jpg", Year: "2026", Rate: "8.7"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("results = %+v, want %+v", got, want)
	}
	if got := bangumiRecommendations(days, time.Friday); len(got) != 1 || got[0].Title != "Tomorrow" {
		t.Fatalf("Friday results = %+v", got)
	}
}
