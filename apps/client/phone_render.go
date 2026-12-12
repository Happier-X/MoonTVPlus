package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed render/NOTICES.txt
var renderNotices string

// Native sessions are owned by a single ready player, not by its URL.
// Sequence numbers also reject late shader compilation or subtitle events.
type phoneRender struct {
	key                        int
	failed                     bool
	seq                        map[string]int
	mode, gpuStatus, assStatus *ui.Signal[string]
	advanced                   *ui.Signal[bool]
	script                     *ui.Signal[string]
	delay                      *ui.Signal[int64]
	ctx                        context.Context
	view                       *ui.Context
}

type renderEvent struct {
	Key, Seq     int
	Kind, Result string
}

func newPhoneRender(delay *ui.Signal[int64]) *phoneRender {
	ctx, cancel := context.WithCancel(context.Background())
	r := &phoneRender{seq: map[string]int{}, mode: ui.NewSignal(""), gpuStatus: ui.NewSignal(""), assStatus: ui.NewSignal(""),
		advanced: ui.NewSignal(false), script: ui.NewSignal(""), delay: delay, ctx: ctx, view: ui.Current()}
	off := mygo.Native(moonAndroidPlugin).On("renderState", func(raw []byte) {
		var e renderEvent
		if json.Unmarshal(raw, &e) == nil && ctx.Err() == nil {
			r.receive(e)
		}
	})
	ui.Watch(delay.Get, func(_, _ int64) {
		if r.script.Peek() != "" {
			r.send("delay")
		}
	})
	ui.OnCleanup(func() { cancel(); off(); r.release(r.key) })
	return r
}

func advancedScript(raw string) string {
	if len(raw) > 2<<20 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return ""
	}
	// Avoid handing malformed or unrelated file types to the native parser.
	text := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	lower := strings.ToLower(text)
	if !strings.HasPrefix(lower, "[script info]") && !strings.HasPrefix(lower, "[v4") && !strings.HasPrefix(lower, "[events]") {
		return ""
	}
	if !strings.Contains(lower, "[events]") || !strings.Contains(lower, "dialogue:") {
		return ""
	}
	return text
}

func (r *phoneRender) receive(e renderEvent) {
	if r.key == 0 || r.key != e.Key || r.seq[e.Kind] != e.Seq {
		return
	}
	switch e.Kind {
	case "gpu":
		switch e.Result {
		case "ready":
			r.gpuStatus.Set("Anime4K CNN ×2 " + r.mode.Peek() + " · 已启用")
		case "off":
			r.gpuStatus.Set("")
		case "size":
			r.mode.Set("")
			r.gpuStatus.Set("片源超过该模型的尺寸限制，保持原画")
		default:
			r.mode.Set("")
			r.gpuStatus.Set("超分不可用或帧率过低，已回到原画")
		}
	case "ass":
		r.advanced.Set(e.Result == "ready")
		if e.Result == "ready" {
			r.assStatus.Set("ASS · libass")
		} else {
			r.assStatus.Set("高级字幕不可用，仅支持文字字幕")
		}
	}
}
func (r *phoneRender) send(kind string) {
	if r.key == 0 {
		return
	}
	r.seq[kind]++
	e := renderEvent{Key: r.key, Seq: r.seq[kind], Kind: kind, Result: "fallback"}
	args := map[string]any{"key": e.Key, "seq": e.Seq, "kind": kind}
	switch kind {
	case "ass":
		args["script"] = r.script.Peek()
	case "delay":
		args["delay"] = r.delay.Peek()
	case "gpu":
		args["mode"] = r.mode.Peek()
	}
	go func() {
		ctx, stop := context.WithTimeout(r.ctx, 5*time.Second)
		defer stop()
		var ok bool
		err := mygo.Native(moonAndroidPlugin).Call(ctx, "renderVideo", args, &ok)
		if (err != nil || !ok) && r.ctx.Err() == nil {
			r.view.Post(func() {
				if r.ctx.Err() == nil {
					r.receive(e)
				}
			})
		}
	}()
}
func (r *phoneRender) unavailable() {
	r.failed = true
	r.mode.Set("")
	r.gpuStatus.Set("播放器暂不支持超分")
	r.advanced.Set(false)
	if r.script.Peek() != "" {
		r.assStatus.Set("高级字幕不可用，仅支持文字字幕")
	}
}

func (r *phoneRender) bind(key int) {
	if r == nil || r.ctx.Err() != nil {
		return
	}
	r.key = key
	r.failed = false
	if r.script.Peek() != "" {
		r.send("delay")
		r.send("ass")
	}
	if r.mode.Peek() != "" {
		r.send("gpu")
	}
}
func (r *phoneRender) release(key int) {
	if r == nil || key == 0 || r.key != key {
		return
	}
	r.key = 0
	r.advanced.Set(false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var ok bool
		_ = mygo.Native(moonAndroidPlugin).Call(ctx, "renderVideo", map[string]any{"kind": "close", "key": key}, &ok)
	}()
}
func (r *phoneRender) setSubtitle(src string) {
	if r == nil {
		return
	}
	had := r.script.Peek() != ""
	r.advanced.Set(false)
	r.script.Set(src)
	if src != "" && r.failed {
		r.assStatus.Set("高级字幕不可用，仅支持文字字幕")
	} else if src != "" {
		r.assStatus.Set("正在准备 ASS 字幕…")
	} else {
		r.assStatus.Set("")
	}
	if had || src != "" {
		r.send("ass")
	}
}
func (r *phoneRender) controls() {
	if r == nil {
		return
	}
	ui.Text("Anime4K CNN 2× 超分").Style(titleStyle)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, item := range []struct{ label, mode string }{{"关闭超分", ""}, {"轻量 S", "S"}, {"标准 M", "M"}} {
			ui.Button(item.label).Style(touchStyle).Disabled(func() bool { return r.mode.Get() == item.mode }).OnClick(func() {
				if r.failed {
					return
				}
				if r.key == 0 {
					r.gpuStatus.Set("请等待播放器就绪")
					return
				}
				r.mode.Set(item.mode)
				r.gpuStatus.Set("正在切换渲染…")
				r.send("gpu")
			})
		}
	})
	ui.Text("S 适合 720p 及以下，M 适合 540p 及以下。耗电增加，过载将自动恢复原画。").Style(mutedStyle)
	ui.Text(r.gpuStatus).Style(mutedStyle)
	showLicense := ui.NewSignal(false)
	ui.Button("渲染组件许可").Style(touchStyle).OnClick(func() { showLicense.Set(!showLicense.Peek()) })
	ui.Show(showLicense.Get, func() {
		for _, section := range strings.Split(renderNotices, "\n\n") {
			ui.Text(section).Style(mutedStyle)
		}
	})
}
