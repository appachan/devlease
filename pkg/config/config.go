// Package config は ~/.config/devlease/config.yaml を読み書きする。
package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/appachan/devlease/pkg/system"
)

// Config は設定ファイルの中身。
type Config struct {
	MaxRunning  MaxRunning `yaml:"max_running"`
	IdleTimeout Duration   `yaml:"idle_timeout"`
	LeaseTTL    Duration   `yaml:"lease_ttl"`
	Android     Android    `yaml:"android"`
	IOS         IOS        `yaml:"ios"`
}

// Duration は、設定ファイルに "15m0s" の形で書く時間。time.Duration のままだとナノ秒の数値で書かれる。
type Duration struct {
	time.Duration
}

func (d Duration) MarshalYAML() (any, error) {
	return d.String(), nil
}

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	v, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("cannot parse duration %q: %w", node.Value, err)
	}
	d.Duration = v
	return nil
}

// MaxRunning は、プラットフォームごとに同時に動かしてよい端末の台数。
type MaxRunning struct {
	Android int `yaml:"android"`
	IOS     int `yaml:"ios"`
}

// Android は、貸し出しの対象にする AVD。
type Android struct {
	// AVDHome は AVD の置き場所。空なら emulator と同じ規則（ANDROID_AVD_HOME、無ければ ~/.android/avd）で決める。
	// devlease を呼ぶシェルによって ANDROID_AVD_HOME があったり無かったりしても、同じ AVD を見るように書いておく。
	AVDHome string          `yaml:"avd_home,omitempty"`
	Devices []AndroidDevice `yaml:"devices"`
}

// AndroidDevice は AVD 1 つ。
type AndroidDevice struct {
	AVD string `yaml:"avd"`
	// API は AVD の API レベル。"36"、"36.1" のような番号か、"CinnamonBun" のような開発コード名。
	API string `yaml:"api"`
}

// IOS は、貸し出しの対象にするシミュレータと WDA の設定。
type IOS struct {
	WDAProject   string      `yaml:"wda_project"`
	WDAPortRange [2]int      `yaml:"wda_port_range"`
	WDAXCTestRun string      `yaml:"wda_xctestrun"`
	Devices      []IOSDevice `yaml:"devices"`
}

// IOSDevice はシミュレータ 1 つ。
type IOSDevice struct {
	UDID    string `yaml:"udid"`
	Runtime string `yaml:"runtime"`
}

// Default は、設定ファイルが無いとき、または値が書かれていないときに使う値。
func Default() Config {
	return Config{
		MaxRunning:  MaxRunning{Android: 2, IOS: 2},
		IdleTimeout: Duration{15 * time.Minute},
		LeaseTTL:    Duration{2 * time.Hour},
		IOS: IOS{
			WDAProject:   "~/.appium/node_modules/appium-xcuitest-driver/node_modules/appium-webdriveragent/WebDriverAgent.xcodeproj",
			WDAPortRange: [2]int{8100, 8109},
		},
	}
}

// DefaultPath は設定ファイルの置き場所。XDG_CONFIG_HOME があればその下、無ければ ~/.config/devlease/config.yaml。
func DefaultPath() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "devlease", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine the home directory: %w", err)
	}
	return filepath.Join(home, ".config", "devlease", "config.yaml"), nil
}

// Load は path の設定を読む。ファイルが無ければ Default を返す。書かれていない値は Default の値になる。
func Load(path string) (Config, error) {
	cfg := Default()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("cannot read the config file: %w", err)
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("cannot parse the config file %s: %w", path, err)
	}
	return cfg, nil
}

// Save は cfg を path に書く。
func Save(path string, cfg Config) error {
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("cannot encode the config as YAML: %w", err)
	}
	return system.AtomicWrite(path, b)
}

// Update は、設定をロックの中で読み直し、fn で書き換えてから保存する。
func Update(ctx context.Context, path string, fn func(*Config) error) error {
	return system.WithLock(ctx, path+".lock", func() error {
		cfg, err := Load(path)
		if err != nil {
			return err
		}
		if err := fn(&cfg); err != nil {
			return err
		}
		return Save(path, cfg)
	})
}

// MatchVersion は、版 version が指定 want に一致するかを返す。want が空なら、どの版にも一致する。
// ドットで区切った上の桁が want と同じなら一致とする。"36" は "36" と "36.1" に、"26" は "26.0" と "26.2" に一致する。
func MatchVersion(version, want string) bool {
	return want == "" || version == want || strings.HasPrefix(version, want+".")
}

// ExpandHome は、先頭の ~/ をホームディレクトリに置き換える。
func ExpandHome(path string) (string, error) {
	if !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine the home directory: %w", err)
	}
	return filepath.Join(home, path[2:]), nil
}
