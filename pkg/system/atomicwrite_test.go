package system

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAtomicWrite(t *testing.T) {
	t.Run("creates the parent directory and writes the file with 0600", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "sub", "state.json")

		require.NoError(t, AtomicWrite(path, []byte("a")))

		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "a", string(got))
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	})

	t.Run("replaces the existing content and leaves no temporary file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		require.NoError(t, AtomicWrite(path, []byte("old")))

		require.NoError(t, AtomicWrite(path, []byte("new")))

		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "new", string(got))
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 1)
	})
}
