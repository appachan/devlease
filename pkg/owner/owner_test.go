package owner

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestProcsStartedAt(t *testing.T) {
	t.Run("reports the running process with a start time in the past", func(t *testing.T) {
		startedAt, ok, err := Procs{}.StartedAt(os.Getpid())

		require.NoError(t, err)
		assert.True(t, ok)
		assert.False(t, startedAt.IsZero())
	})

	t.Run("reports a finished process as not running", func(t *testing.T) {
		cmd := exec.Command("true")
		require.NoError(t, cmd.Run())

		_, ok, err := Procs{}.StartedAt(cmd.Process.Pid)

		require.NoError(t, err)
		assert.False(t, ok)
	})
}

func TestArgv0(t *testing.T) {
	t.Run("returns the path the process was started with", func(t *testing.T) {
		got, err := argv0(os.Getpid())

		require.NoError(t, err)
		assert.Equal(t, os.Args[0], got)
	})
}

func TestFind(t *testing.T) {
	t.Run("falls back to the session leader when no claude process is an ancestor", func(t *testing.T) {
		if os.Getenv("CLAUDECODE") != "" {
			t.Skip("cannot test this inside Claude Code, where a claude process is always an ancestor")
		}
		o, err := Find()

		require.NoError(t, err)
		sid, err := unix.Getsid(0)
		require.NoError(t, err)
		assert.Equal(t, sid, o.PID)
	})
}
