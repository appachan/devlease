package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	t.Run("returns the defaults when the file does not exist", func(t *testing.T) {
		cfg, err := Load(filepath.Join(t.TempDir(), "config.yaml"))

		require.NoError(t, err)
		assert.Equal(t, Default(), cfg)
	})

	t.Run("keeps the defaults for values the file does not set", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte("idle_timeout: 1m\nandroid:\n  devices:\n    - { avd: E2E_API36, api: 36 }\n"), 0o600))

		cfg, err := Load(path)

		require.NoError(t, err)
		assert.Equal(t, time.Minute, cfg.IdleTimeout.Duration)
		assert.Equal(t, 2*time.Hour, cfg.LeaseTTL.Duration)
		assert.Equal(t, []AndroidDevice{{AVD: "E2E_API36", API: "36"}}, cfg.Android.Devices)
	})

	t.Run("reads back what Save wrote", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		cfg := Default()
		cfg.Android.Devices = []AndroidDevice{{AVD: "E2E_API36", API: "36"}, {AVD: "E2E_API36_1", API: "36.1"}}
		cfg.IOS.Devices = []IOSDevice{{UDID: "AB956DF0", Runtime: "26.2"}}

		require.NoError(t, Save(path, cfg))
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Contains(t, string(b), "idle_timeout: 15m0s")
		got, err := Load(path)

		require.NoError(t, err)
		assert.Equal(t, cfg, got)
	})
}

func TestMatchVersion(t *testing.T) {
	tests := []struct {
		version, want string
		match         bool
	}{
		{"36", "", true},
		{"36", "36", true},
		{"36.1", "36", true},
		{"36.1", "36.1", true},
		{"36", "36.1", false},
		{"361", "36", false},
		{"26.2", "26", true},
		{"26.2", "26.0", false},
		{"CinnamonBun", "CinnamonBun", true},
		{"CinnamonBun", "37", false},
	}
	for _, tt := range tests {
		t.Run("version "+tt.version+" against "+tt.want, func(t *testing.T) {
			assert.Equal(t, tt.match, MatchVersion(tt.version, tt.want))
		})
	}
}
