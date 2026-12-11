package main

// 源站寻片的关键词搜索：网页版 /source-search 的搜索模式在原生端的对应实现。
//
// 接口与网页完全一致（src/app/api/source-search/search/route.ts）：
//
//	GET /api/source-search/search?source=&keyword=&page=  -> {results, total, page, pageCount}
//
// 搜索范围就是当前选中的来源；切到别的来源时沿用同一关键词重新搜索。
// 浏览模式（来源 → 分类 → 片单）保持原样，提交关键词后才切到搜索模式。

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sourceSearchTimeout 与 a.load 的 25 秒一致：站内还要向上游片源请求 10 秒。
const sourceSearchTimeout = 25 * time.Second

// sourceKeywordPage 是搜索响应的首版子集，字段与网页端返回体一致。
type sourceKeywordPage struct {
	Results   []searchResult `json:"results"`
	Total     int            `json:"total"`
	Page      int            `json:"page"`
	PageCount int            `json:"pageCount"`
}

// sourceKeywordSearchPath 组装关键词搜索请求；缺少来源或关键词时不发请求。
func sourceKeywordSearchPath(endpoint, source, keyword string, page int) string {
	keyword = strings.TrimSpace(keyword)
	if endpoint == "" || strings.TrimSpace(source) == "" || keyword == "" || page < 1 {
		return ""
	}
	params := url.Values{
		"source":  {source},
		"keyword": {keyword},
		"page":    {strconv.Itoa(page)},
	}
	return endpoint + "/search?" + params.Encode()
}

// sourceKeywordPager 决定当前页能显示哪些翻页按钮：
// 上一页只在第 2 页起出现，下一页只在接口给出更多页时出现。
func sourceKeywordPager(page, pageCount int) (previous, next bool) {
	return page > 1, pageCount > page && page >= 1
}

// latestRequest 让一个视图里只有最新一次请求生效：再发一次请求会取消上一次的
// 上下文，apply 时再核对令牌，慢到的旧响应因此覆盖不了新结果。
// 三个方法都只在界面线程上调用（发起在渲染或点击里，核对在 a.win.Update 里）。
type latestRequest struct {
	cancel context.CancelFunc
	token  int
}

func (l *latestRequest) start(timeout time.Duration) (context.Context, context.CancelFunc, int) {
	l.stop()
	l.token++
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	l.cancel = cancel
	return ctx, cancel, l.token
}

func (l *latestRequest) current(token int) bool { return l.token == token }

// stop 取消在途请求，并让它的令牌失效：离开页面后迟到的响应不再被采纳。
func (l *latestRequest) stop() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.token++
}

// sourceKeywordResults 展示某个来源下的关键词搜索结果：加载、空态、错误重试与翻页。
func (a *app) sourceKeywordResults(endpoint, source, keyword string, session *latestRequest, revision *ui.Signal[int], leave func()) {
	page, reload := ui.NewSignal(1), ui.NewSignal(0)
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
			ui.Text("搜索结果："+keyword).Style(titleStyle, s.Grow(1), s.MinWidth(0))
			ui.Button("返回分类浏览").Style(touchStyle).OnClick(leave)
		})
		ui.Dynamic(func() {
			index := page.Get()
			reload.Get()
			revision.Get()
			path := sourceKeywordSearchPath(endpoint, source, keyword, index)
			if path == "" {
				return
			}
			result := ui.NewSignal[*sourceKeywordPage](nil)
			problem := ui.NewSignal[error](nil)
			ctx, cancel, token := session.start(sourceSearchTimeout)
			a.runRequest(ctx, cancel, func(ctx context.Context, client *apiClient) func() {
				out, err := requestJSON[sourceKeywordPage](ctx, client, path)
				return func() {
					if !session.current(token) {
						return
					}
					if err != nil {
						problem.Set(err)
						return
					}
					result.Set(&out)
				}
			})
			ui.Dynamic(func() {
				data, err := result.Get(), problem.Get()
				switch {
				case err != nil:
					a.catalogError(err, reload)
				case data == nil:
					ui.Text("正在搜索…").Style(mutedStyle)
				default:
					if len(data.Results) == 0 {
						ui.Text("没有找到「" + keyword + "」相关内容").Style(mutedStyle)
					} else {
						mediaGrid(data.Results, a.resultCard)
					}
					previous, next := sourceKeywordPager(index, data.PageCount)
					if !previous && !next {
						return
					}
					ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
						if previous {
							ui.Button("上一页").Style(touchStyle).OnClick(func() { page.Set(index - 1) })
						}
						if data.PageCount > 1 {
							ui.Text("第 "+strconv.Itoa(index)+" / "+strconv.Itoa(data.PageCount)+" 页").Style(mutedStyle, s.Grow(1))
						}
						if next {
							ui.Button("下一页").Style(touchStyle).OnClick(func() { page.Set(index + 1) })
						}
					})
				}
			})
		})
	})
}
