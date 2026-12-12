package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/mobile"
)

type chatLine struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	Tools     []chatTool `json:"toolCalls,omitempty"`
	Summaries []string   `json:"compressedSummaries,omitempty"`
}

type chatTool struct {
	interrupted bool
	Name        string          `json:"name"`
	Args        json.RawMessage `json:"args,omitempty"`
	Result      string          `json:"result,omitempty"`
	OK          *bool           `json:"ok,omitempty"`
}
type chatEvent struct {
	Text, Error, Type, Status, Summary, Content, CompressedSummary string
	chatTool
}

func (line *chatLine) update(e chatEvent) {
	switch e.Type {
	case "context_compressed":
		if e.Summary != "" {
			line.Summaries = append(line.Summaries, e.Summary)
		}
	case "tool":
		if e.Name == "" {
			return
		}
		if e.Status == "start" {
			if len(line.Tools) < 64 {
				line.Tools = append(line.Tools, chatTool{Name: e.Name, Args: e.Args})
			}
			return
		}
		if e.Status != "done" && e.Status != "failed" {
			return
		}
		for i := range line.Tools {
			call := &line.Tools[i]
			if call.Name == e.Name && call.OK == nil {
				ok := e.Status == "done" && (e.OK == nil || *e.OK)
				call.OK, call.Result = &ok, e.Result
				break
			}
		}
	}
	if e.CompressedSummary != "" {
		line.Summaries = append(line.Summaries, e.CompressedSummary)
	}
}

func (call chatTool) summary() (string, string) {
	label := map[string]string{
		"get_current_time": "获取当前时间", "web_search": "联网搜索", "fetch_page": "抓取网页",
		"douban_lookup": "豆瓣数据", "tmdb_lookup": "TMDB 数据", "get_user_favorites": "读取收藏", "get_user_recent": "最近观看",
	}[call.Name]
	if label == "" {
		label = truncateRunes(call.Name, 48)
	}
	var args struct {
		Query, URL string
		ID         json.RawMessage
		Trending   bool
	}
	_ = json.Unmarshal(call.Args, &args)
	key := ""
	switch call.Name {
	case "web_search":
		key = args.Query
	case "fetch_page":
		if u, e := url.Parse(args.URL); e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" {
			// Query strings, fragments and credentials can contain private data.
			key = u.Hostname()
		}
	case "tmdb_lookup", "douban_lookup":
		key = args.Query
		if call.Name == "tmdb_lookup" && args.Trending {
			key = "热榜"
		} else if key == "" {
			id := strings.Trim(string(args.ID), "\"")
			if atoi(id) > 0 {
				key = "ID " + id
			}
		}
	}
	return label, truncateRunes(strings.Join(strings.Fields(key), " "), 60)
}

// A stream can close between a tool's start and done messages. Keep the
// interrupted state in the local transcript without claiming a result.
func (line *chatLine) finishTools() {
	for i := range line.Tools {
		if line.Tools[i].OK == nil {
			line.Tools[i].interrupted = true
		}
	}
}

func chatSteps(calls []chatTool) {
	for _, call := range calls {
		label, key := call.summary()
		status := "执行中"
		if call.interrupted {
			status = "已中断"
		} else if call.OK != nil {
			if *call.OK {
				status = "完成"
			} else {
				status = "失败"
			}
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			ui.Row().Style(rowStyle, s.Width(s.Fill)).Children(func() {
				if status == "执行中" {
					ui.Spinner().Style(s.Width(16), s.Height(16))
				}
				ui.Text(label).Style(equalCellStyle, s.SingleLine(true))
				state := ui.Text(status).Style(mutedStyle)
				if status == "失败" || status == "已中断" {
					state.Style(dangerStyle)
				}
			})
			if key != "" {
				ui.Text(key).Style(mutedStyle, s.Width(s.Fill), s.SingleLine(true))
			}
			if call.Result != "" {
				open := ui.NewSignal(false)
				ui.Button(func() string {
					if open.Get() {
						return "收起结果"
					}
					return "查看结果"
				}).Style(touchStyle).OnClick(func() { open.Set(!open.Peek()) })
				ui.Show(open, func() { ui.Text(call.Result).Style(s.Width(s.Fill)) })
			}
		})
	}
}

func readAI(r io.Reader, stream bool, emit func(chatEvent)) error {
	r = io.LimitReader(r, 2<<20)
	if !stream {
		var v chatEvent
		if err := json.NewDecoder(r).Decode(&v); err != nil {
			return err
		}
		if v.Error != "" {
			return errors.New("AI 服务未能完成回复")
		}
		v.Text = v.Content
		emit(v)
		return nil
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, 512<<10)
	for scanner.Scan() {
		raw, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		raw = strings.TrimSpace(raw)
		if raw == "[DONE]" {
			return nil
		}
		if raw == "" {
			continue
		}
		var v chatEvent
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		if v.Error != "" {
			return errors.New("AI 服务未能完成回复")
		}
		if v.Text != "" || v.Type == "tool" || v.Type == "context_compressed" {
			emit(v)
		}
	}
	return scanner.Err()
}

func (c *apiClient) askAI(ctx context.Context, message string, video map[string]any, history []chatLine, emit func(chatEvent)) error {
	body := map[string]any{"message": message, "history": append([]chatLine{}, history...)}
	if video != nil {
		body["context"] = video
	}
	before := c.currentToken()
	open := func() (*http.Response, error) {
		return c.open(ctx, "POST", "/api/ai/chat", "text/event-stream, application/json", body)
	}
	resp, err := open()
	if err != nil {
		return err
	}
	if resp.StatusCode == 401 && before != "" {
		resp.Body.Close()
		if err = c.refreshIfCurrent(ctx, before); err != nil {
			return err
		}
		resp, err = open()
		if err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return &apiError{Status: resp.StatusCode, Message: "AI 问片请求失败"}
	}
	return readAI(resp.Body, strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream"), emit)
}

func (a *app) rememberChat(key string, lines []chatLine) {
	if a.chats == nil {
		return
	}
	if i := slices.Index(a.chatKeys, key); i >= 0 {
		a.chatKeys = slices.Delete(a.chatKeys, i, i+1)
	}
	if len(lines) == 0 {
		delete(a.chats, key)
		return
	}
	if len(a.chatKeys) >= 12 {
		delete(a.chats, a.chatKeys[0])
		a.chatKeys = a.chatKeys[1:]
	}
	a.chatKeys = append(a.chatKeys, key)
	a.chats[key] = lines
}

func (a *app) aiButton(detail *searchResult, episode int) {
	if a.mobileConfig == nil {
		return
	}
	ui.Show(func() bool {
		c := a.mobileConfig.Get()
		return c.AIEnabled && ((detail == nil && c.AIEnableHomepageEntry) || (detail != nil && episode == 0 && c.AIEnableVideoCardEntry) || (episode > 0 && c.AIEnablePlayPageEntry))
	}, func() {
		open := ui.NewSignal(false)
		if detail == nil {
			homeAction("AI 问片", "M5 7h14v12H5z M12 7V3H9 M2 11v4 M22 11v4 M9 12v2 M15 12v2", func() { open.Set(true) })
		} else {
			ui.Button("AI 问片").Style(touchStyle).OnClick(func() { open.Set(true) })
		}
		mobile.Sheet(open, mobile.SheetOptions{Label: "AI 问片", Detents: []float32{.88}}, func() {
			t := a.task()
			input, answer := ui.NewSignal(""), ui.NewSignal("")
			steps := ui.NewSignalFunc([]chatTool(nil), nil)
			key := "home"
			var video map[string]any
			heading := "AI 问片"
			if detail != nil {
				heading += " · " + detail.Title
				key = phoneKey(detail.Title, detail.Year, detail.TypeName, a.api.scope.special(detail.Source))
				video = map[string]any{"title": detail.Title, "year": detail.Year, "douban_id": detail.DoubanID}
				if episode > 0 {
					video["currentEpisode"] = episode
				}
			}
			history := ui.NewSignalFunc(slices.Clone(a.chats[key]), nil)
			scroll := ui.NewScrollState()
			ui.Effect(func() { history.Get(); answer.Get(); steps.Get(); scroll.ScrollTo(0, math.MaxFloat32) })
			link := ui.NewSignal("")
			options := &markdown.Options{OnLink: func(dest string) { link.Set(dest) }}
			ui.Dynamic(func() {
				dest := link.Get()
				if dest == "" {
					return
				}
				show := ui.NewSignal(true)
				ui.AlertDialog(show, "回复中的链接", dest, ui.AlertButton{Label: "取消", OnClick: func() { link.Set("") }}, ui.AlertButton{Label: "复制地址", OnClick: func() { mygo.Clipboard.WriteText(dest); link.Set("") }})
			})
			var stop context.CancelFunc
			send := func() {
				q := strings.TrimSpace(input.Peek())
				if q == "" || t.busy.Peek() {
					return
				}
				prior := history.Peek()
				t.busy.Set(true)
				t.status.Set("")
				input.Set("")
				answer.Set("")
				steps.Set(nil)
				history.Set(append(prior, chatLine{Role: "user", Content: q}))
				ctx, cancel := context.WithTimeout(t.ctx, 90*time.Second)
				stop = cancel
				a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
					var buf strings.Builder
					line := chatLine{Role: "assistant"}
					err := c.askAI(ctx, q, video, prior[max(0, len(prior)-16):], func(event chatEvent) {
						line.update(event)
						var tools []chatTool
						if event.Type == "tool" {
							tools = slices.Clone(line.Tools)
						}
						buf.WriteString(event.Text)
						current := buf.String()
						a.win.Update(func() {
							if ctx.Err() == nil && c == a.api {
								if tools != nil {
									steps.Set(tools)
								}
								answer.Set(current)
							}
						})
					})
					return func() {
						t.busy.Set(false)
						answer.Set("")
						steps.Set(nil)
						if err != nil || buf.Len() == 0 {
							history.Set(prior)
							input.Set(q)
							line.finishTools()
							steps.Set(line.Tools)
							t.status.Set("未收到有效回复，请重试")
							return
						}
						line.finishTools()
						line.Content = buf.String()
						done := append(history.Peek(), line)
						done = slices.Clone(done[max(0, len(done)-16):])
						history.Set(done)
						a.rememberChat(key, done)
					}
				})
			}
			ui.Column().Style(pageStyle).Children(func() {
				ui.Row().Style(rowStyle).Children(func() {
					ui.Text(heading).Style(titleStyle, equalCellStyle, s.SingleLine(true))
					ui.Button("清空").Disabled(t.busy).OnClick(func() { a.rememberChat(key, nil); history.Set(nil); steps.Set(nil); t.status.Set("") })
					ui.Button("关闭").OnClick(func() { open.Set(false) })
				})
				ui.ScrollView().TrackScroll(scroll).Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Dynamic(func() {
							if len(history.Get()) == 0 {
								cfg := a.mobileConfig.Get()
								welcome := firstNonempty(cfg.AIDefaultMessageNoVideo, "输入片名、剧情或喜好，询问影片信息或获取推荐。")
								if detail != nil {
									welcome = strings.Replace(firstNonempty(cfg.AIDefaultMessageWithVideo, "想了解《{title}》的更多信息吗？我可以帮你查询剧情、演员、评价等。"), "{title}", detail.Title, 1)
								}
								ui.Text(welcome).Style(mutedStyle)
								questions := []string{"推荐一些高分电影", "最近有什么新电影上映？"}
								if detail != nil {
									questions = []string{detail.Title + "讲的是什么故事？", detail.Title + "这部作品评价怎么样？", detail.Title + "有没有续集？"}
								}
								for _, q := range questions {
									ui.Button(q).Style(touchStyle).OnClick(func() { input.Set(q) })
								}
							}
							for _, line := range history.Get() {
								ui.Column().Style(sectionStyle).Children(func() {
									if line.Role == "user" {
										ui.Text("我").Style(s.TextColor(s.Palette.Accent))
									} else {
										ui.Text("AI").Style(mutedStyle)
										chatSteps(line.Tools)
										for _, summary := range line.Summaries {
											ui.Text("较早对话已压缩 · " + summary).Style(mutedStyle)
										}
									}
									if line.Role == "assistant" {
										markdown.View(line.Content, options)
									} else {
										ui.Text(line.Content)
									}
								})
							}
						})
						ui.Dynamic(func() { chatSteps(steps.Get()) })
						markdown.View(answer, options)
						t.feedback()
					})
				})
				ui.Row().Style(rowStyle).Children(func() {
					ui.TextInput(input).Placeholder("想看什么？").ReadOnly(t.busy).OnSubmit(send).Style(equalCellStyle, s.MinHeight(44))
					ui.Show(t.busy, func() {
						ui.Button("停止").Style(touchStyle).OnClick(func() {
							stop()
							t.busy.Set(false)
							h := history.Peek()
							input.Set(h[len(h)-1].Content)
							history.Set(h[:len(h)-1])
							steps.Set(nil)
							answer.Set("")
						})
					}, func() { ui.PrimaryButton("发送").Style(touchStyle).OnClick(send) })
				})
			})
		})
	})
}
