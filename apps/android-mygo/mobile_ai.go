package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

type chatLine struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func readAI(r io.Reader, stream bool, emit func(string)) error {
	r = io.LimitReader(r, 2<<20)
	if !stream {
		var v struct{ Content string }
		if err := json.NewDecoder(r).Decode(&v); err != nil {
			return err
		}
		emit(v.Content)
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
		var v struct{ Text, Error string }
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		if v.Error != "" {
			return errors.New("AI 服务未能完成回复")
		}
		if v.Text != "" {
			emit(v.Text)
		}
	}
	return scanner.Err()
}

func (c *apiClient) askAI(ctx context.Context, message string, video map[string]any, history []chatLine, emit func(string)) error {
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

func (a *app) aiButton(detail *searchResult, episode int) {
	if a.mobileConfig == nil {
		return
	}
	ui.Show(func() bool {
		c := a.mobileConfig.Get()
		return c.AIEnabled && ((detail == nil && c.AIEnableHomepageEntry) || (detail != nil && episode == 0 && c.AIEnableVideoCardEntry) || (episode > 0 && c.AIEnablePlayPageEntry))
	}, func() {
		open := ui.NewSignal(false)
		style := touchStyle
		if detail == nil {
			style = homePill
		}
		ui.Button("AI 问片").Style(style).OnClick(func() { open.Set(true) })
		mobile.Sheet(open, mobile.SheetOptions{Label: "AI 问片", Detents: []float32{.88}}, func() {
			t := a.task()
			input, answer := ui.NewSignal(""), ui.NewSignal("")
			history := ui.NewSignalFunc([]chatLine(nil), nil)
			var video map[string]any
			heading := "AI 问片"
			if detail != nil {
				heading += " · " + detail.Title
				video = map[string]any{"title": detail.Title, "year": detail.Year, "douban_id": detail.DoubanID}
				if episode > 0 {
					video["currentEpisode"] = episode
				}
			}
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
				history.Set(append(prior, chatLine{"user", q}))
				ctx, cancel := context.WithTimeout(t.ctx, 90*time.Second)
				stop = cancel
				a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
					var buf strings.Builder
					err := c.askAI(ctx, q, video, prior[max(0, len(prior)-16):], func(chunk string) {
						buf.WriteString(chunk)
						current := buf.String()
						a.win.Update(func() {
							if ctx.Err() == nil && c == a.api {
								answer.Set(current)
							}
						})
					})
					return func() {
						t.busy.Set(false)
						answer.Set("")
						if err != nil || buf.Len() == 0 {
							history.Set(prior)
							input.Set(q)
							t.status.Set("未收到有效回复，请重试")
							return
						}
						history.Set(append(history.Peek(), chatLine{"assistant", buf.String()}))
					}
				})
			}
			ui.Column().Style(pageStyle).Children(func() {
				ui.Row().Style(rowStyle).Children(func() {
					ui.Text(heading).Style(titleStyle, equalCellStyle, s.SingleLine(true))
					ui.Button("清空").Disabled(t.busy).OnClick(func() { history.Set(nil); t.status.Set("") })
					ui.Button("关闭").OnClick(func() { open.Set(false) })
				})
				ui.ScrollView().Style(scrollBodyStyle).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Dynamic(func() {
							if len(history.Get()) == 0 {
								ui.Text("输入片名、剧情或喜好，询问影片信息或获取推荐。").Style(mutedStyle)
							}
							for _, line := range history.Get() {
								ui.Column().Style(sectionStyle).Children(func() {
									if line.Role == "user" {
										ui.Text("我").Style(s.TextColor(s.Palette.Accent))
									} else {
										ui.Text("AI").Style(mutedStyle)
									}
									ui.Text(line.Content)
								})
							}
						})
						ui.Text(answer)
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
							answer.Set("")
						})
					}, func() { ui.PrimaryButton("发送").Style(touchStyle).OnClick(send) })
				})
			})
		})
	})
}
