package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/appachan/devlease/pkg/config"
	"github.com/appachan/devlease/pkg/device/android"
	"github.com/appachan/devlease/pkg/device/ios"
	"github.com/appachan/devlease/pkg/lease"
	"github.com/appachan/devlease/pkg/owner"
	"github.com/appachan/devlease/pkg/system"
)

const (
	platformAndroid = "android"
	platformIOS     = "ios"
)

// app は、各コマンドが使う設定と部品をまとめたもの。
type app struct {
	cfgPath  string
	avdHome  string
	cfg      config.Config
	stateDir string
	exec     system.Executor
	alloc    *lease.Allocator
	ios      *ios.Backend
	wda      *ios.WDA
}

func newApp() (*app, error) {
	cfgPath, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	stateDir, err := lease.DefaultDir()
	if err != nil {
		return nil, err
	}
	avdHome, err := config.ExpandHome(cfg.Android.AVDHome)
	if err != nil {
		return nil, err
	}
	if avdHome == "" {
		if avdHome, err = android.DefaultAVDHome(); err != nil {
			return nil, err
		}
	}
	exec := system.ExecExecutor{}
	logDir := filepath.Join(stateDir, "logs")
	a := &app{
		cfgPath:  cfgPath,
		avdHome:  avdHome,
		cfg:      cfg,
		stateDir: stateDir,
		exec:     exec,
		ios:      &ios.Backend{Exec: exec},
		wda:      &ios.WDA{Exec: exec, LogDir: logDir},
	}
	a.alloc = &lease.Allocator{
		Store: lease.NewStore(stateDir),
		Backends: map[string]lease.Backend{
			platformAndroid: &android.Backend{Exec: exec, AVDHome: avdHome, LogDir: logDir},
			platformIOS:     a.ios,
		},
		Procs:        owner.Procs{},
		MaxRunning:   map[string]int{platformAndroid: a.cfg.MaxRunning.Android, platformIOS: a.cfg.MaxRunning.IOS},
		Self:         owner.Self,
		Cleanup:      func(l lease.Lease) { ios.Stop(l.WDAPID) },
		LeaseTTL:     cfg.LeaseTTL.Duration,
		IdleTimeout:  cfg.IdleTimeout.Duration,
		PollInterval: 5 * time.Second,
		Now:          time.Now,
		Log:          os.Stderr,
	}
	return a, nil
}

// printJSON は、v を JSON で stdout に書く。stdout には JSON だけを出す。
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("cannot write JSON: %w", err)
	}
	return nil
}
