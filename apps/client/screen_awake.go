package main

// 播放期间保持屏幕常亮。
//
// 走 MyGo 官方宿主能力 mygo.Power.KeepAwake：Android 端最终是
// HostImpl.keepAwake 在当前 Activity 的窗口上
// addFlags / clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
// （mygo v1.0.0-beta.8，internal/mobile/android/mygo/src/main/java/dev/mygo/HostImpl.kt）。
// 它随窗口可见性生效，不是唤醒锁，也不额外申请权限；窗口不再显示时系统照常息屏。
// 播放视图是挂在同一个 Activity 里的 TextureView，所以全屏、换集、换源都不受影响。
//
// 只在 Android 上请求：Windows 端沿用原有行为，不因这次修复改变桌面电源策略。

import (
	"runtime"
	"sync"

	"github.com/egoist/mygo"
)

const screenAwakeReason = "MoonTVPlus 正在播放视频"

// screenAwake 保证同一时刻只有最新挂载的播放器持有常亮请求：
//
//   - claim 在挂载时领一个令牌，并立刻归还上一个挂载的持有，
//     防止新挂载迟迟不播时旧持有残留；
//   - hold 只认最新令牌，旧挂载的迟到回调拿不到常亮；
//   - drop 只归还自己的持有，页面重建或离开播放页时不会误清后来的请求。
type screenAwake struct {
	mu      sync.Mutex
	latest  uint64
	held    bool
	release func()
	// acquire 仅供测试替换；为空时使用系统请求。
	acquire func(reason string) func()
}

func (s *screenAwake) claim() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest++
	s.releaseLocked()
	return s.latest
}

func (s *screenAwake) hold(owner uint64, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner != s.latest || s.held {
		return
	}
	acquire := s.acquire
	if acquire == nil {
		acquire = acquireScreenAwake
	}
	s.release = acquire(reason)
	s.held = true
}

func (s *screenAwake) drop(owner uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner == s.latest {
		s.releaseLocked()
	}
}

func (s *screenAwake) releaseLocked() {
	if !s.held {
		return
	}
	if s.release != nil {
		s.release()
	}
	s.release, s.held = nil, false
}

// acquireScreenAwake 请求系统保持屏幕常亮，返回归还函数；非 Android 平台不请求。
func acquireScreenAwake(reason string) func() {
	if runtime.GOOS != "android" {
		return nil
	}
	return mygo.Power.KeepAwake(reason, true)
}
