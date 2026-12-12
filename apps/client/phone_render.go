package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

//go:embed render/NOTICES.txt
var renderNotices string

// Native sessions are owned by a single ready player, not by its URL.
// Sequence numbers also reject late shader compilation or subtitle events.
type phoneRender struct {
	store                      sessionStore
	preset                     *ui.Signal[string]
	scale2                     *ui.Signal[int]
	saveProblem                *ui.Signal[string]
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

func newPhoneRender(delay *ui.Signal[int64], store sessionStore, prefs settings) *phoneRender {
	ctx, cancel := context.WithCancel(context.Background())
	mode, scale := animePrefs(prefs)
	r := &phoneRender{store: store, preset: ui.NewSignal(mode), scale2: ui.NewSignal(scale), saveProblem: ui.NewSignal(""), seq: map[string]int{}, mode: ui.NewSignal(""), gpuStatus: ui.NewSignal(""), assStatus: ui.NewSignal(""),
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
			r.gpuStatus.Set(fmt.Sprintf("Anime4K %s · %g× 已启用", r.mode.Peek(), float64(r.multiplier())/2))
		case "off":
			r.gpuStatus.Set("")
		case "size":
			r.mode.Set("")
			r.gpuStatus.Set("片源超过该模型的尺寸限制，保持原画")
		default:
			if webMode(r.mode.Peek()) {
				r.mode.Set("S")
				r.gpuStatus.Set("当前档位超出设备能力，尝试轻量 S 2×")
				r.send("gpu")
				return
			}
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
		args["scale2"] = r.multiplier()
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
	r.animeControls()
	ui.Text(r.gpuStatus).Style(mutedStyle)
	showLicense := ui.NewSignal(false)
	ui.Button("渲染组件许可").Style(touchStyle).OnClick(func() { showLicense.Set(!showLicense.Peek()) })
	ui.Show(showLicense.Get, func() {
		for _, section := range strings.Split(renderNotices, "\n\n") {
			ui.Text(section).Style(mutedStyle)
		}
	})
}

var animeModes = []struct{ key, label string }{
	{"A", "A 快速"}, {"B", "B 平衡"}, {"C", "C 质量"},
	{"AA", "AA 增强快速"}, {"BB", "BB 增强平衡"}, {"CA", "CA 最高质量"},
}

func webMode(mode string) bool {
	for _, item := range animeModes {
		if mode == item.key {
			return true
		}
	}
	return false
}

func animePrefs(p settings) (string, int) {
	mode := p.AnimeMode
	if !webMode(mode) {
		mode = "A"
	}
	switch p.AnimeScale {
	case 1.5, 2, 3, 4:
		return mode, int(p.AnimeScale * 2)
	}
	return mode, 4
}

func (r *phoneRender) multiplier() int {
	if webMode(r.mode.Peek()) {
		return r.scale2.Peek()
	}
	return 4
}

func (r *phoneRender) switchGPU(mode string) {
	if r.failed {
		return
	}
	if r.key == 0 && mode != "" {
		r.gpuStatus.Set("请等待播放器就绪")
		return
	}
	r.mode.Set(mode)
	r.gpuStatus.Set("正在切换渲染…")
	r.send("gpu")
}

func (r *phoneRender) preference(mode string, scale int) {
	p := r.store.loadSettings()
	p.AnimeMode, p.AnimeScale = mode, float64(scale)/2
	r.preset.Set(mode)
	r.scale2.Set(scale)
	r.saveProblem.Set("")
	if r.store.saveSettings(p) != nil {
		r.saveProblem.Set("偏好保存失败，本次播放仍可使用")
	}
	if webMode(r.mode.Peek()) {
		r.switchGPU(mode)
	}
}

func (r *phoneRender) animeControls() {
	ui.Text("Anime4K 超分").Style(titleStyle)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		ui.Button("启用所选模式").Style(touchStyle).Disabled(func() bool { return webMode(r.mode.Get()) }).OnClick(func() { r.switchGPU(r.preset.Peek()) })
		ui.Button("关闭超分").Style(touchStyle).Disabled(func() bool { return r.mode.Get() == "" }).OnClick(func() { r.switchGPU("") })
	})
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, item := range animeModes {
			ui.Button(item.label).Style(touchStyle).Disabled(func() bool { return r.preset.Get() == item.key }).OnClick(func() { r.preference(item.key, r.scale2.Peek()) })
		}
	})
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, scale := range []int{3, 4, 6, 8} {
			ui.Button(fmt.Sprintf("%g×", float64(scale)/2)).Style(touchStyle).Disabled(func() bool { return r.scale2.Get() == scale }).OnClick(func() { r.preference(r.preset.Peek(), scale) })
		}
	})
	ui.Text(r.saveProblem).Style(mutedStyle)
	ui.Text("点播和直播共用模式与倍率，新播放默认关闭。高负载时尝试轻量 S，再回到原画。").Style(mutedStyle)
	ui.Row().Style(rowStyle, s.Wrap(true)).Children(func() {
		for _, item := range []struct{ key, label string }{{"S", "轻量 S 2×"}, {"M", "标准 M 2×"}} {
			ui.Button(item.label).Style(touchStyle).Disabled(func() bool { return r.mode.Get() == item.key }).OnClick(func() { r.switchGPU(item.key) })
		}
	})
}

func (r *phoneRender) liveMenu(full *ui.Signal[bool]) {
	open := ui.NewSignal(false)
	ui.Show(func() bool { return !full.Get() }, func() {
		ui.Button("直播超分").Style(touchStyle).OnClick(func() { open.Set(true) })
	})
	mobile.Sheet(open, mobile.SheetOptions{Label: "直播超分", Detents: []float32{.78, .95}}, func() {
		ui.ScrollView().Style(scrollBodyStyle).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(r.controls)
		})
	})
}
