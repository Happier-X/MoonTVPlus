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
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

const (
	tokenSecretKey = "moontv-session-token"
	tokenFileName  = "session-token"
	settingsName   = "settings.json"
)

type settings struct {
	AnimeMode            string                     `json:"anime4k_mode,omitempty"`
	AnimeScale           float64                    `json:"anime4k_scale,omitempty"`
	SaveLive             bool                       `json:"saveLivePlayRecords,omitempty"`
	LiveSpeed            bool                       `json:"liveAutoSpeedTest,omitempty"`
	NoVertical           bool                       `json:"disableDuanjuVertical,omitempty"`
	DisableDanmaku       *bool                      `json:"disableAutoLoadDanmaku,omitempty"`
	DanmakuLimit         *int                       `json:"danmakuMaxCount,omitempty"`
	QuickSeconds         int64                      `json:"quickForwardSeconds,omitempty"`
	PhoneNotifications   bool                       `json:"phoneNotifications,omitempty"`
	EpisodeFilter        episodeFilter              `json:"episode_filter,omitzero"`
	DisableBackdrop      bool                       `json:"tmdb_backdrop_disabled,omitempty"`
	DisableEpisodeTitles bool                       `json:"disableEpisodeTitleFetch,omitempty"`
	EpisodeCorrections   map[string]phoneCorrection `json:"episode_corrections,omitempty"`

	SpecialSite          string         `json:"special_site,omitempty"`
	SpecialUntil         int64          `json:"special_until,omitempty"`
	Comments             commentOptions `json:"comments,omitzero"`
	AnnouncementDigest   string         `json:"announcement_digest,omitempty"`
	HomeModules          []homeModule   `json:"home_modules,omitempty"`
	ExactSearch          bool           `json:"exact_search,omitempty"`
	AggregateSearch      bool           `json:"aggregate_search,omitempty"`
	HideContinueWatching bool           `json:"hide_continue_watching,omitempty"`
	SiteURL              string         `json:"site_url"`
	Username             string         `json:"username"`
	LastQuery            string         `json:"last_query"`
	Theme                string         `json:"theme,omitempty"`
	DisableAutoSource    bool           `json:"disable_auto_source,omitempty"`
	NextEpisodePreCache  bool           `json:"next_episode_pre_cache,omitempty"`
	AutoNext             bool           `json:"auto_next,omitempty"`
	PlaybackSpeed        int            `json:"playback_speed,omitempty"`
	SeekSeconds          int64          `json:"seek_seconds,omitempty"`
	IntroSeconds         int64          `json:"intro_seconds,omitempty"`
	OutroSeconds         int64          `json:"outro_seconds,omitempty"`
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

// NSH 1.9.43 stores its string map in files/nsh/<app ID>/storage.json.
// MyGo uses files/<app name> as PathUserData. Leave the NSH file intact.
func (d *deviceStore) importNSHSession() error {
	if runtime.GOOS != "android" || d.dir == "" {
		return nil
	}
	// A saved MyGo config also records that import already ran, so signing
	// out cannot restore an old token at the next startup.
	if _, err := os.Stat(d.settingsPath()); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	path := filepath.Join(filepath.Dir(d.dir), "nsh", "com.moontvplus.phone", "storage.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var legacy map[string]string
	if err := json.Unmarshal(data, &legacy); err != nil {
		return err
	}
	if _, err := normalizeSiteURL(legacy["server"]); err == nil && legacy["token"] != "" {
		if err := d.saveToken(legacy["token"]); err != nil {
			return err
		}
	}
	return d.saveSettings(settings{
		SiteURL: legacy["server"], Username: legacy["username"], LastQuery: legacy["last_search"],
	})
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
	file, err := os.CreateTemp(d.dir, "settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (d *deviceStore) loadToken() (string, error) {
	if path := d.tokenPath(); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(data)), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	value, err := mygo.Secrets.Get(tokenSecretKey)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", nil
	}
	return strings.TrimSpace(string(value)), err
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
			return d.removeTokenFile()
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
	secretErr := mygo.Secrets.Delete(tokenSecretKey)
	if errors.Is(secretErr, mygo.ErrSecretNotFound) {
		secretErr = nil
	}
	return errors.Join(secretErr, d.removeTokenFile())
}

func (d *deviceStore) removeTokenFile() error {
	if path := d.tokenPath(); path != "" {
		err := os.Remove(path)
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
