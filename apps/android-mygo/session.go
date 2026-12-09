package main

// 会话与设置存储：token 走系统密钥库（Android 上是应用私有目录 + keystore 加密的
// 密钥），站点地址与用户名这类非机密走应用数据目录的 JSON 文件。
//
// 口径：token 只落本地，不打印、不进日志、不拼进错误文案。

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

const (
	tokenSecretKey = "moontv-session-token"
	tokenFileName  = "session-token"
	settingsName   = "settings.json"
)

type settings struct {
	SiteURL         string `json:"site_url"`
	Username        string `json:"username"`
	LastQuery       string `json:"last_query"`
	AutoNext        bool   `json:"auto_next"`
	Theme           string `json:"theme"`
	ExactSearch     bool   `json:"exact_search"`
	AggregateSearch bool   `json:"aggregate_search"`
	HideContinue    bool   `json:"hide_continue"`
	PlaybackSpeed   int    `json:"playback_speed"`
	SeekSeconds     int64  `json:"seek_seconds"`
	IntroSeconds    int64  `json:"intro_seconds"`
	OutroSeconds    int64  `json:"outro_seconds"`
}

// sessionStore 是会话存储的平台边界：换 Keychain / keystore / 加密文件只改实现。
type sessionStore interface {
	loadSettings() settings
	saveSettings(s settings) error
	loadToken() (string, error)
	saveToken(token string) error
	clearToken() error
}

type deviceStore struct {
	dir string
}

func newDeviceStore() *deviceStore {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Printf("读取应用数据目录失败，设置与会话将不保存：%v", err)
		return &deviceStore{}
	}
	return &deviceStore{dir: dir}
}

func (d *deviceStore) settingsPath() string {
	if d.dir == "" {
		return ""
	}
	return filepath.Join(d.dir, settingsName)
}

func (d *deviceStore) loadSettings() settings {
	var s settings
	path := d.settingsPath()
	if path == "" {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if err := json.Unmarshal(data, &s); err != nil {
		log.Printf("站点设置文件无法解析，按未配置处理：%v", err)
		return settings{}
	}
	return s
}

func (d *deviceStore) saveSettings(s settings) error {
	path := d.settingsPath()
	if path == "" {
		return errors.New("没有可写的应用数据目录")
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func (d *deviceStore) loadToken() (string, error) {
	if path := d.tokenPath(); path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			return strings.TrimSpace(string(data)), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	value, err := mygo.Secrets.Get(tokenSecretKey)
	if err == nil {
		return strings.TrimSpace(string(value)), nil
	}
	if !errors.Is(err, mygo.ErrSecretNotFound) {
		// 只报错类别，不打印内容。
		log.Printf("系统密钥库读取失败，尝试应用私有会话文件：%v", err)
	}

	return "", nil
}

func (d *deviceStore) tokenPath() string {
	if d.dir == "" {
		return ""
	}
	return filepath.Join(d.dir, tokenFileName)
}

func (d *deviceStore) saveToken(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return d.clearToken()
	}

	// mygo.Secrets 单条上限 2560 字节；超长的登录令牌直接走私有文件回退。
	if len(token) <= mygo.MaxSecretSize {
		secretErr := mygo.Secrets.Set(tokenSecretKey, []byte(token))
		if secretErr == nil {
			path := d.tokenPath()
			if path == "" {
				return nil
			}
			if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				return nil
			}
			// Update the fallback if it cannot be removed, since it is read first.
			return os.WriteFile(path, []byte(token), 0o600)
		}
		log.Printf("系统密钥库写入失败，改存应用私有会话文件：%v", secretErr)
	}

	path := d.tokenPath()
	if path == "" {
		return errors.New("没有可写的应用数据目录，无法保存登录会话")
	}
	return os.WriteFile(path, []byte(token), 0o600)
}

func (d *deviceStore) clearToken() error {
	var clearErr error
	if err := mygo.Secrets.Delete(tokenSecretKey); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		clearErr = err
	}
	if path := d.tokenPath(); path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			clearErr = errors.Join(clearErr, err)
		}
	}
	return clearErr
}
