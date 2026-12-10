package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type updateDevice struct {
	Build     int64
	Directory string
}

type releaseUpdateUI struct {
	busy    *ui.Signal[bool]
	status  *ui.Signal[string]
	release *ui.Signal[releaseManifest]
	file    *ui.Signal[string]
}

func newReleaseUpdateUI() releaseUpdateUI {
	return releaseUpdateUI{
		busy:    ui.NewSignal(false),
		status:  ui.NewSignal(""),
		release: ui.NewSignal(releaseManifest{}),
		file:    ui.NewSignal(""),
	}
}

func (a *app) releaseUpdateControls() {
	state := a.update
	ui.Button("检查应用更新").Style(touchStyle).Disabled(state.busy).OnClick(func() {
		a.runReleaseUpdate("正在检查更新…", func() func() {
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			var device updateDevice
			err := mygo.Native("moonplayer").Call(ctx, "releaseUpdateDevice", nil, &device)
			var release releaseManifest
			if err == nil {
				release, err = checkReleaseUpdate(ctx, device.Build)
			}
			return func() {
				if err != nil {
					state.status.Set("检查更新失败，请稍后重试")
					log.Printf("检查应用更新失败: %v", err)
					return
				}
				if state.release.Get() != release {
					state.file.Set("")
				}
				state.release.Set(release)
				if release.Version == "" {
					state.status.Set("已是最新版本")
				} else {
					state.status.Set("发现新版本 " + release.Version)
				}
			}
		})
	})
	ui.Show(func() bool { return state.release.Get().Version != "" && state.file.Get() == "" }, func() {
		ui.Button("下载更新").Style(touchStyle).Disabled(state.busy).OnClick(func() {
			release := state.release.Get()
			a.runReleaseUpdate("正在测速…", func() func() {
				file, err := a.downloadRelease(release)
				return func() {
					if err != nil {
						state.status.Set("下载失败，所有可用来源均未通过下载或校验，请重试")
						log.Printf("应用更新下载失败: %v", err)
						return
					}
					state.file.Set(file)
					state.status.Set("安装包已校验，可以安装")
				}
			})
		})
	})
	ui.Show(func() bool { return state.file.Get() != "" }, func() {
		ui.Button("安装更新").Style(touchStyle).Disabled(state.busy).OnClick(func() {
			args := releaseInstallArgs(state.release.Get(), state.file.Get())
			a.runReleaseUpdate("正在校验安装包…", func() func() {
				ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
				defer cancel()
				var started bool
				err := mygo.Native("moonplayer").Call(ctx, "releaseUpdateInstall", args, &started)
				return func() {
					switch {
					case err != nil:
						state.file.Set("")
						state.status.Set("无法打开安装包，请重新下载")
						log.Printf("打开更新安装包失败: %v", err)
					case !started:
						state.status.Set("允许安装未知应用后，返回并点击安装更新")
					default:
						state.status.Set("请在系统安装器确认更新")
					}
				}
			})
		})
	})
	ui.Show(func() bool { return state.status.Get() != "" }, func() {
		ui.Text(state.status).Style(mutedStyle)
	})
}

func (a *app) runReleaseUpdate(status string, work func() func()) {
	a.update.busy.Set(true)
	a.update.status.Set(status)
	go func() {
		done := work()
		a.win.Update(func() {
			done()
			a.update.busy.Set(false)
		})
	}()
}

func releaseInstallArgs(release releaseManifest, path string) map[string]any {
	return map[string]any{
		"path":        path,
		"size":        release.Size,
		"sha256":      release.SHA256,
		"version":     release.Version,
		"versionCode": release.VersionCode,
	}
}

func (a *app) downloadRelease(release releaseManifest) (string, error) {
	deviceCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var device updateDevice
	native := mygo.Native("moonplayer")
	if err := native.Call(deviceCtx, "releaseUpdateDevice", nil, &device); err != nil {
		return "", err
	}
	if err := os.MkdirAll(device.Directory, 0700); err != nil {
		return "", err
	}
	client := updateClient(false)
	for _, source := range rankReleaseSources(context.Background(), client, release) {
		file, err := os.CreateTemp(device.Directory, "download-*.apk")
		if err != nil {
			return "", err
		}
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		err = fetchReleaseAPK(ctx, client, release, source, file, func(host string, count int64) {
			a.win.Update(func() {
				a.update.status.Set(fmt.Sprintf("下载中 · %s · %d%%", host, count*100/release.Size))
			})
		})
		stop()
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			verify, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			err = native.Call(verify, "releaseUpdateValidate", releaseInstallArgs(release, file.Name()), nil)
			cancel()
		}
		if err == nil {
			path := filepath.Join(device.Directory, "release.apk")
			err = os.Rename(file.Name(), path)
			if err == nil {
				return path, nil
			}
		}
		os.Remove(file.Name())
		log.Printf("更新来源 #%d 校验或传输失败: %v", source.index+1, err)
	}
	return "", fmt.Errorf("没有成功下载并通过校验的来源")
}
