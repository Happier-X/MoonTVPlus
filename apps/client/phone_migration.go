package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const backupLimit int64 = 128 << 20

var migrationDenied = errors.New("仅允许当前 HTTPS 站点的站长迁移数据")

// Exports and imports are single-shot. Never automatically retry an import
// after a timeout. The server may already have begun replacing its database.
func (c *apiClient) migrationRequest(ctx context.Context, role, op, password string, source io.Reader, size int64) (*http.Response, error) {
	if role != "owner" || !strings.HasPrefix(c.base, "https://") || password == "" || c.currentToken() == "" || c.checkBase() != nil {
		return nil, migrationDenied
	}
	if op != "export" && op != "import" {
		return nil, migrationDenied
	}
	if _, err := c.adminState(ctx, role); err != nil {
		return nil, migrationDenied
	}
	var body io.Reader
	var length int64
	content := "application/json"
	if op == "export" {
		payload, _ := json.Marshal(map[string]string{"password": password})
		body = bytes.NewReader(payload)
		length = int64(len(payload))
	} else {
		if source == nil || size < 1 || size > backupLimit {
			return nil, errors.New("备份文件为空或超过 128 MB")
		}
		var framing bytes.Buffer
		mw := multipart.NewWriter(&framing)
		if err := mw.WriteField("password", password); err != nil {
			return nil, err
		}
		if _, err := mw.CreateFormFile("file", "moontv-backup.dat"); err != nil {
			return nil, err
		}
		split := framing.Len()
		if err := mw.Close(); err != nil {
			return nil, err
		}
		content = mw.FormDataContentType()
		body = io.MultiReader(bytes.NewReader(framing.Bytes()[:split]), io.LimitReader(source, size), bytes.NewReader(framing.Bytes()[split:]))
		length = int64(framing.Len()) + size
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+"/api/admin/data_migration/"+op, body)
	if err != nil {
		return nil, migrationDenied
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", content)
	token := c.currentToken()
	if token == "" {
		return nil, migrationDenied
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cookie", "auth="+token)
	client := *c.http
	client.Timeout = 5 * time.Minute
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("连接中断，操作结果未知，请先检查站点状态")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, errors.New("迁移未获成功确认，请检查权限、备份和站点状态")
	}
	return resp, nil
}

func (c *apiClient) exportBackup(ctx context.Context, password, dir string, save func(string, string) (string, error)) string {
	resp, err := c.migrationRequest(ctx, "owner", "export", password, nil, 0)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/octet-stream") || resp.ContentLength > backupLimit {
		return "站点未返回可保存的加密备份"
	}
	tmp, err := os.CreateTemp(dir, "moon-*.dat")
	if err != nil {
		return "无法创建临时备份"
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, backupLimit+1))
	closed := tmp.Close()
	if err != nil || closed != nil || n == 0 || n > backupLimit || ctx.Err() != nil || resp.ContentLength > 0 && n != resp.ContentLength {
		return "未取得完整备份"
	}
	dest, err := save(tmp.Name(), "moontv-backup-"+time.Now().Format("20060102-150405")+".dat")
	if err != nil {
		return "保存失败"
	}
	if dest == "" {
		return "已取消保存"
	}
	return "已保存加密备份"
}

func (c *apiClient) importBackup(ctx context.Context, password, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "无法打开加密备份"
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "备份文件无效"
	}
	resp, err := c.migrationRequest(ctx, "owner", "import", password, f, info.Size())
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	var result struct{ ImportedUsers *int }
	if json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result) != nil || result.ImportedUsers == nil || *result.ImportedUsers < 0 {
		return "导入结果未知，请先检查站点状态"
	}
	return fmt.Sprintf("已导入 %d 个用户，请重新登录刷新配置", *result.ImportedUsers)
}

func cleanPickedBackup(cache, path string) {
	// MyGo's Android picker copies the selected document into cache/picked.
	// Never delete the original document, even if the picker backend changes.
	if cache == "" || path == "" {
		return
	}
	dir := filepath.Dir(path)
	if filepath.Dir(dir) == filepath.Join(cache, "picked") && filepath.Ext(path) == ".dat" {
		_ = os.Remove(path)
		_ = os.Remove(dir)
	}
}
func (a *app) adminMigration(data adminSnapshot, t mobileTask) {
	if data.Role != "owner" || !strings.HasPrefix(a.api.base, "https://") {
		return
	}
	visible := ui.NewSignal(false)
	ui.Button("数据迁移 · 站长").Style(touchStyle, s.Width(s.Fill)).Disabled(t.busy).OnClick(func() { visible.Set(!visible.Peek()) })
	ui.Show(visible, func() {
		ui.Text("备份包含全站账号和配置。仅选择本人可信备份。导入会先清空现有数据，无法撤销，请先导出。").Style(dangerStyle)
		cache, err := mygo.App.Path(mygo.PathCache)
		if err != nil || cache == "" {
			ui.Text("应用缓存不可用")
			return
		}
		password, path, target := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
		site := a.api.base
		ui.OnCleanup(func() { password.Set(""); cleanPickedBackup(cache, path.Peek()) })
		ui.TextInput(password).Password(true).Autocorrect(false).ReadOnly(t.busy).Placeholder("备份密码").Label("备份密码").Style(touchStyle, s.Width(s.Fill))
		start := func(importing bool) {
			if t.busy.Peek() || a.api.base != site || a.mobileConfig.Peek().ManageUsersRole != "owner" {
				return
			}
			pw, file := password.Peek(), path.Peek()
			if pw == "" {
				t.status.Set("请填写备份密码")
				return
			}
			if importing && (file == "" || target.Peek() != site) {
				t.status.Set("请先选择文件并完整输入当前站点地址")
				return
			}
			password.Set("")
			target.Set("")
			t.busy.Set(true)
			t.status.Set("请等待站点完成操作，勿重复提交")
			ctx, cancel := context.WithTimeout(t.ctx, 6*time.Minute)
			a.runRequest(ctx, cancel, func(ctx context.Context, c *apiClient) func() {
				var result string
				if importing {
					result = c.importBackup(ctx, pw, file)
					cleanPickedBackup(cache, file)
				} else {
					result = c.exportBackup(ctx, pw, cache, mygo.Dialog.SaveCopy)
				}
				return func() {
					if importing {
						path.Set("")
					}
					t.busy.Set(false)
					t.status.Set(result)
				}
			})
		}
		confirmedAdminAction(t, "导出加密备份", "确认导出全站数据并在系统文件选择器中保存？", func() { start(false) })
		ui.Button("选择可信 .dat 备份").Style(touchStyle).Disabled(t.busy).OnClick(func() {
			t.busy.Set(true)
			t.status.Set("")
			go func() {
				files, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择站点备份", Filters: []mygo.FileFilter{{Name: "站点备份", Extensions: []string{"dat"}}}})
				a.win.Update(func() {
					t.busy.Set(false)
					if err != nil || len(files) != 1 {
						return
					}
					file := files[0]
					if t.ctx.Err() != nil || !visible.Peek() || filepath.Ext(file) != ".dat" {
						cleanPickedBackup(cache, file)
						return
					}
					cleanPickedBackup(cache, path.Peek())
					path.Set(file)
					target.Set("")
				})
			}()
		})
		ui.Show(func() bool { return path.Get() != "" }, func() {
			ui.Text(func() string { return "已选 " + filepath.Base(path.Get()) + "，请完整输入 " + site }).Style(mutedStyle)
			ui.TextInput(target).Autocorrect(false).ReadOnly(t.busy).Label("确认站点").Style(touchStyle, s.Width(s.Fill))
			confirmedAdminAction(t, "清空并恢复数据", "确认用所选备份覆盖 "+site+" 的全部用户、配置和记录？中途失败也可能丢失数据。", func() { start(true) })
		})
		t.feedback()
	})
}
