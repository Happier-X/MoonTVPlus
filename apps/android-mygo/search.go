package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (c *apiClient) streamSearch(ctx context.Context, query string, onSource func([]searchResult)) error {
	path := "/api/search/ws?q=" + url.QueryEscape(query)
	token := c.currentToken()
	response, err := c.open(ctx, http.MethodGet, path, "text/event-stream", nil)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusUnauthorized && token != "" {
		response.Body.Close()
		if err := c.refreshIfCurrent(ctx, token); err != nil {
			return err
		}
		response, err = c.open(ctx, http.MethodGet, path, "text/event-stream", nil)
		if err != nil {
			return err
		}
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusMethodNotAllowed ||
		(response.StatusCode == http.StatusOK && !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream")) {
		results, err := c.search(ctx, query)
		if err == nil {
			onSource(results)
		}
		return err
	}
	if response.StatusCode != http.StatusOK {
		return &apiError{Status: response.StatusCode, Message: http.StatusText(response.StatusCode)}
	}
	return readSearchStream(response.Body, onSource)
}

func readSearchStream(body io.Reader, onSource func([]searchResult)) error {
	scanner := bufio.NewScanner(io.LimitReader(body, maxAPIRead))
	scanner.Buffer(make([]byte, 32<<10), 2<<20)
	for scanner.Scan() {
		payload, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event struct {
			Type    string
			Results []searchResult
		}
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			return err
		}
		switch event.Type {
		case "source_result":
			if len(event.Results) > 0 {
				onSource(event.Results)
			}
		case "complete":
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("搜索连接提前断开")
}

func (a *app) searchHints(onEdit *func()) {
	pageCtx, stop := context.WithCancel(context.Background())
	ui.OnCleanup(stop)
	history := ui.NewSignalFunc[[]string](nil, nil)
	suggestions := ui.NewSignalFunc[[]string](nil, nil)
	reload := func() {
		ctx, cancel := context.WithTimeout(pageCtx, 10*time.Second)
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			words, _ := requestJSON[[]string](ctx, client, "/api/searchhistory")
			return func() { history.Set(words) }
		})
	}
	reload()
	cancelPrevious := func() {}
	*onEdit = func() {
		cancelPrevious()
		suggestions.Set(nil)
		keyword := strings.TrimSpace(a.query.Get())
		if keyword == "" {
			reload()
			return
		}
		ctx, cancel := context.WithTimeout(pageCtx, 6*time.Second)
		cancelPrevious = cancel
		a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
			select {
			case <-ctx.Done():
				return func() {}
			case <-time.After(300 * time.Millisecond):
			}
			result, _ := requestJSON[struct {
				Suggestions []struct{ Text string }
			}](ctx, client, "/api/search/suggestions?q="+url.QueryEscape(keyword))
			words := make([]string, 0, len(result.Suggestions))
			for _, suggestion := range result.Suggestions {
				if suggestion.Text != "" {
					words = append(words, suggestion.Text)
				}
			}
			return func() {
				if strings.TrimSpace(a.query.Get()) == keyword && !a.busy.Get() {
					suggestions.Set(words)
				}
			}
		})
	}
	ui.Dynamic(func() {
		if a.busy.Get() {
			return
		}
		words := suggestions.Get()
		empty := strings.TrimSpace(a.query.Get()) == ""
		if empty {
			words = history.Get()
		}
		if len(words) == 0 {
			return
		}
		if empty {
			ui.Row().Style(rowStyle, s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("搜索历史").Style(mutedStyle)
				ui.Button("清空").Style(touchStyle).OnClick(func() {
					ctx, cancel := context.WithTimeout(pageCtx, 15*time.Second)
					a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
						_, err := client.do(ctx, http.MethodDelete, "/api/searchhistory", nil)
						return func() {
							if err != nil {
								a.notice.Set(humanError(err))
								return
							}
							history.Set(nil)
						}
					})
				})
			})
		}
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			for _, word := range words[:min(len(words), 5)] {
				ui.Button(word).Style(touchStyle).OnClick(func() {
					cancelPrevious()
					suggestions.Set(nil)
					a.query.Set(word)
					a.searchNow()
				})
			}
		})
	})
}

func (a *app) visibleSearchResults() []searchResult {
	items := a.results.Get()
	exact, aggregate := a.exactSearch.Get(), a.aggregateSearch.Get()
	if !exact && !aggregate {
		return items
	}
	query := strings.ToLower(strings.TrimSpace(a.query.Get()))
	seen := make(map[[2]string]bool)
	visible := make([]searchResult, 0, len(items))
	for _, item := range items {
		title := strings.ToLower(strings.TrimSpace(item.Title))
		if exact && !strings.Contains(title, query) {
			continue
		}
		key := [2]string{title, item.Year}
		if aggregate && title != "" && item.Year != "" && item.Year != "unknown" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		visible = append(visible, item)
	}
	return visible
}
