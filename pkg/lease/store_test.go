package lease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	helperEnv    = "DEVLEASE_TEST_STORE_HELPER"
	helperDirEnv = "DEVLEASE_TEST_STORE_DIR"
)

// TestMain は、別プロセスの排他を確かめるときに、このテストのバイナリを子プロセスとして使う。
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(runIncrementHelper())
	}
	os.Exit(m.Run())
}

// runIncrementHelper は、状態の貸し出しの件数を 1 件増やす。読んでから書くまでの間に別のプロセスが割り込めば、件数が失われる。
func runIncrementHelper() int {
	s := NewStore(os.Getenv(helperDirEnv))
	err := s.Update(context.Background(), func(st *State) error {
		st.Leases = append(st.Leases, Lease{ID: strconv.Itoa(len(st.Leases))})
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func TestStoreUpdate(t *testing.T) {
	t.Run("returns an empty state when the file does not exist", func(t *testing.T) {
		s := NewStore(t.TempDir())

		st, err := s.Read(context.Background())

		require.NoError(t, err)
		assert.Empty(t, st.Leases)
		assert.NotNil(t, st.Devices)
	})

	t.Run("does not write back when fn returns an error", func(t *testing.T) {
		s := NewStore(t.TempDir())
		require.NoError(t, s.Update(context.Background(), func(st *State) error {
			st.Leases = append(st.Leases, Lease{ID: "kept"})
			return nil
		}))

		err := s.Update(context.Background(), func(st *State) error {
			st.Leases = append(st.Leases, Lease{ID: "discarded"})
			return errors.New("fail")
		})

		require.Error(t, err)
		st, err := s.Read(context.Background())
		require.NoError(t, err)
		require.Len(t, st.Leases, 1)
		assert.Equal(t, "kept", st.Leases[0].ID)
	})

	t.Run("serializes updates from separate processes", func(t *testing.T) {
		dir := t.TempDir()
		const n = 20
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				cmd := exec.Command(os.Args[0], "-test.run=^$")
				cmd.Env = append(os.Environ(), helperEnv+"=1", helperDirEnv+"="+dir)
				if out, err := cmd.CombinedOutput(); err != nil {
					errs <- fmt.Errorf("%w: %s", err, out)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}

		st, err := NewStore(dir).Read(context.Background())
		require.NoError(t, err)
		assert.Len(t, st.Leases, n)
	})
}
