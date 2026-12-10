package main

import (
	"context"
	"errors"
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
			deviceCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			deviceErr := mygo.Native(moonAndroidPlugin).Call(deviceCtx, "releaseUpdateDevice", nil, &device)
			stop()
			var release releaseManifest
			var err error
			if deviceErr == nil && device.Build > 0 {
				release, err = checkReleaseUpdate(ctx, device.Build)
			}
			return func() {
				if deviceErr != nil || device.Build <= 0 {
					state.status.Set("无法读取安装版本，请确认当前使用的是官方正式包")
					return
				}
				if err != nil {
					state.release.Set(releaseManifest{})
					state.file.Set("")
					switch {
					case errors.Is(err, errUpdateStale):
						state.status.Set("更新渠道版本低于当前安装版本，请稍后重试")
					case errors.Is(err, errUpdateManifest):
						state.status.Set("暂时无法验证更新清单，请稍后重试")
					default:
						state.status.Set("无法连接 GitHub 或官网更新服务，请检查网络后重试")
					}
					return
				}
				if state.release.Get() != release {
					state.file.Set("")
				}
				state.release.Set(release)
				switch {
				case release.Version == "" && release.fromWebsite:
					state.status.Set("已安装官网当前发布的版本")
				case release.Version == "":
					state.status.Set("已是最新版本")
				default:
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
				err := mygo.Native(moonAndroidPlugin).Call(ctx, "releaseUpdateInstall", args, &started)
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
	native := mygo.Native(moonAndroidPlugin)
	if err := native.Call(deviceCtx, "releaseUpdateDevice", nil, &device); err != nil {
		return "", err
	}
	if err := os.MkdirAll(device.Directory, 0700); err != nil {
		return "", err
	}
	mirror := updateClient(nil)
	for _, source := range rankReleaseSources(context.Background(), mirror, release) {
		client := mirror
		switch {
		case source.address == websiteAPKURL:
			client = updateClient(websiteDownloadHost)
		case source.index == 0:
			client = updateClient(githubUpdateHost)
		}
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
		log.Printf("更新来源 #%d 校验或传输失败", source.index+1)
	}
	return "", fmt.Errorf("没有成功下载并通过校验的来源")
}
