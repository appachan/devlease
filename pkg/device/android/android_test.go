package android

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseEmulatorSerials(t *testing.T) {
	t.Run("returns emulators that are ready and skips physical devices and offline emulators", func(t *testing.T) {
		out := "List of devices attached\nemulator-5554\tdevice\n39041JEHN05327\tdevice\nemulator-5556\toffline\n\n"

		assert.Equal(t, []string{"emulator-5554", "emulator-5556"}, parseEmulatorSerials(out))
	})
}

func TestFreePort(t *testing.T) {
	t.Run("returns the smallest even port that no emulator uses", func(t *testing.T) {
		assert.Equal(t, 5554, freePort(nil))
		assert.Equal(t, 5558, freePort([]string{"emulator-5554", "emulator-5556", "emulator-5560"}))
	})
}

func TestListAVDs(t *testing.T) {
	t.Run("reads the API level from the target line of each ini file", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "E2E_API36.ini"), []byte("avd.ini.encoding=UTF-8\npath=/x/E2E_API36.avd\ntarget=android-36\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Minor.ini"), []byte("target=android-36.1\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Preview.ini"), []byte("target=android-CinnamonBun\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.ini"), []byte("path=/x\n"), 0o600))

		avds, err := ListAVDs(dir)

		require.NoError(t, err)
		assert.Equal(t, []AVD{{Name: "E2E_API36", API: "36"}, {Name: "Minor", API: "36.1"}, {Name: "Preview", API: "CinnamonBun"}}, avds)
	})
}

func TestInstances(t *testing.T) {
	t.Run("returns the AVD of every emulator process for both -avd and @ forms, counting two instances of one AVD twice", func(t *testing.T) {
		cmds := []string{
			"/sdk/emulator/qemu/darwin-aarch64/qemu-system-aarch64 -avd E2E_API36 -port 5554 -no-snapshot-save",
			"/sdk/emulator/qemu/darwin-aarch64/qemu-system-aarch64 -avd E2E_API36 -read-only",
			"/sdk/emulator/qemu/darwin-aarch64/qemu-system-aarch64-headless @E2E_API31 -no-window",
			"/sdk/emulator/emulator -avd E2E_API31",
		}

		assert.Equal(t, []string{"E2E_API36", "E2E_API36", "E2E_API31"}, instances(cmds))
	})
}
