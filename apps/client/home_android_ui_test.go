package main

import (
	"reflect"
	"testing"
)

func TestAndroidHomeDefaultSections(t *testing.T) {
	sections := visibleHomeSections(normalizeHomeModules(nil))
	want := []homeSection{
		{"hotMovies", "热门电影", "/browse/movie"},
		{"hotDuanju", "热播短剧", "/shorts"},
		{"bangumiCalendar", "新番放送", "/browse/anime"},
		{"hotTvShows", "热门剧集", "/browse/tv"},
		{"hotVarietyShows", "热门综艺", "/browse/show"},
		{"upcomingContent", "即将上映", ""},
	}
	if !reflect.DeepEqual(sections, want) {
		t.Fatalf("sections = %#v", sections)
	}
}

func TestAndroidHomeImportLayout(t *testing.T) {
	modules, ok := decodeHomeModules(`[
  {"id":"hotMovies","enabled":false,"order":2},
  {"id":"unknown","enabled":true,"order":0},
  {"id":"hotDuanju","enabled":true,"order":1},
  {"id":"hotMovies","enabled":true,"order":4}
 ]`)
	if !ok || len(modules) != 6 || modules[0].ID != "hotDuanju" || modules[1].Enabled {
		t.Fatalf("layout = %#v, %v", modules, ok)
	}
	sections := visibleHomeSections(modules)
	if len(sections) != 5 || sections[0].id != "hotDuanju" || sections[1].id != "bangumiCalendar" {
		t.Fatalf("visible = %#v", sections)
	}
	for _, invalid := range []string{"", "null", "{}", "[broken]"} {
		if _, ok := decodeHomeModules(invalid); ok {
			t.Fatalf("accepted %q", invalid)
		}
	}
}

func TestSourceSearchVideosRoute(t *testing.T) {
	if got := catalogVideoPath(sourceSearchEndpoint, "one/two", "17", 2, false); got != "/api/source-search/videos?categoryId=17&page=2&source=one%2Ftwo" {
		t.Fatalf("path = %q", got)
	}
	if got := catalogVideoPath(sourceSearchEndpoint, "source", "", 1, false); got != "" {
		t.Fatalf("path without category = %q", got)
	}
}
