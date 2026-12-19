package lease

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// fakeBackend は、起動している端末を map で持つ偽物の Backend。
type fakeBackend struct {
	mu      sync.Mutex
	running map[string]string
	bootErr error
	// broken の端末は起動に失敗する
	broken      map[string]bool
	shutdownErr error
	booted      []string
	shutdown    []string
}

func (b *fakeBackend) Running(context.Context) (map[string]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := map[string]string{}
	for k, v := range b.running {
		m[k] = v
	}
	return m, nil
}

func (b *fakeBackend) Instances(context.Context) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var ids []string
	for k := range b.running {
		ids = append(ids, k)
	}
	return ids, nil
}

func (b *fakeBackend) Boot(_ context.Context, id string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bootErr != nil {
		return "", b.bootErr
	}
	if b.broken[id] {
		return "", errors.New(id + " is broken")
	}
	b.booted = append(b.booted, id)
	b.running[id] = "serial-" + id
	return "serial-" + id, nil
}

func (b *fakeBackend) Shutdown(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.shutdown = append(b.shutdown, id)
	if b.shutdownErr != nil {
		return b.shutdownErr
	}
	delete(b.running, id)
	return nil
}

// fakeProcs は、生きているプロセスの開始時刻を map で持つ偽物の ProcessChecker。
type fakeProcs map[int]time.Time

func (p fakeProcs) StartedAt(pid int) (time.Time, bool, error) {
	at, ok := p[pid]
	return at, ok, nil
}

var (
	alice = Owner{PID: 100, StartedAt: t0.Add(-time.Hour), SessionID: "session-a"}
	bob   = Owner{PID: 200, StartedAt: t0.Add(-time.Hour), SessionID: "session-b"}
	self  = Owner{PID: 300, StartedAt: t0.Add(-time.Minute)}
)

type harness struct {
	a       *Allocator
	backend *fakeBackend
	procs   fakeProcs
	now     time.Time
}

func newHarness(t *testing.T, running map[string]string) *harness {
	t.Helper()
	h := &harness{
		backend: &fakeBackend{running: running},
		procs:   fakeProcs{alice.PID: alice.StartedAt, bob.PID: bob.StartedAt, self.PID: self.StartedAt},
		now:     t0,
	}
	h.a = &Allocator{
		Store:        NewStore(t.TempDir()),
		Backends:     map[string]Backend{"android": h.backend},
		Procs:        h.procs,
		MaxRunning:   map[string]int{"android": 2},
		Self:         func() (Owner, error) { return self, nil },
		LeaseTTL:     2 * time.Hour,
		IdleTimeout:  15 * time.Minute,
		PollInterval: time.Millisecond,
		Now:          func() time.Time { return h.now },
		Log:          io.Discard,
	}
	return h
}

func req(owner Owner, candidates ...string) Request {
	return Request{Platform: "android", Candidates: candidates, Owner: owner}
}

// bootAndRelease は、devlease に端末を起動させて、すぐに返す。
func bootAndRelease(t *testing.T, h *harness, id string) {
	t.Helper()
	l, err := h.a.Acquire(context.Background(), req(alice, id))
	require.NoError(t, err)
	require.NoError(t, h.a.Release(context.Background(), l.ID))
}

func TestAcquire(t *testing.T) {
	ctx := context.Background()

	t.Run("lends a running device that nobody has borrowed", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})

		l, err := h.a.Acquire(ctx, req(alice, "API36"))

		require.NoError(t, err)
		assert.Equal(t, "API36", l.DeviceID)
		assert.Equal(t, "emulator-5554", l.Serial)
		assert.Equal(t, t0.Add(2*time.Hour), l.ExpiresAt)
		assert.Empty(t, h.backend.booted)
	})

	t.Run("does not lend a device that is already borrowed", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		_, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)

		_, err = h.a.Acquire(ctx, req(bob, "API36"))

		require.ErrorContains(t, err, "are all leased")
	})

	t.Run("prefers the device the same session borrowed last", func(t *testing.T) {
		h := newHarness(t, map[string]string{"A": "emulator-5554", "B": "emulator-5556"})
		l, err := h.a.Acquire(ctx, req(alice, "B"))
		require.NoError(t, err)
		require.NoError(t, h.a.Release(ctx, l.ID))

		// resume したセッションは、同じセッション ID で別の PID になる
		resumed := Owner{PID: 101, StartedAt: t0, SessionID: alice.SessionID}
		h.procs[resumed.PID] = resumed.StartedAt
		l, err = h.a.Acquire(ctx, req(resumed, "A", "B"))

		require.NoError(t, err)
		assert.Equal(t, "B", l.DeviceID)
	})

	t.Run("boots a stopped device, marks it as booted by devlease, and leaves no booting record on the lease", func(t *testing.T) {
		h := newHarness(t, map[string]string{})

		l, err := h.a.Acquire(ctx, req(alice, "API36"))

		require.NoError(t, err)
		assert.Equal(t, []string{"API36"}, h.backend.booted)
		assert.False(t, l.Booting)
		assert.Nil(t, l.Booter)
		assert.Equal(t, "serial-API36", l.Serial)
		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.True(t, st.Devices["android:API36"].BootedByDevlease)
		assert.Equal(t, []Lease{l}, st.Leases)
	})

	t.Run("does not boot when max_running devices are already running, counting devices it does not manage", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554", "Unregistered": "emulator-5556"})
		_, err := h.a.Acquire(ctx, req(bob, "API36"))
		require.NoError(t, err)

		_, err = h.a.Acquire(ctx, req(alice, "API31"))

		require.ErrorContains(t, err, "2 android devices are already running")
		assert.Empty(t, h.backend.booted)
	})

	t.Run("stops the device devlease booted and nobody leased for the longest to stay within max_running", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		bootAndRelease(t, h, "A")
		h.now = t0.Add(time.Minute)
		bootAndRelease(t, h, "B")

		l, err := h.a.Acquire(ctx, req(bob, "C"))

		require.NoError(t, err)
		assert.Equal(t, "C", l.DeviceID)
		assert.Equal(t, []string{"A"}, h.backend.shutdown)
		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.False(t, st.Devices["android:A"].BootedByDevlease)
		assert.Len(t, st.Leases, 1)
	})

	t.Run("does not stop a device started by hand to stay within max_running", func(t *testing.T) {
		h := newHarness(t, map[string]string{"A": "emulator-5554", "B": "emulator-5556"})

		_, err := h.a.Acquire(ctx, req(bob, "C"))

		require.ErrorContains(t, err, "2 android devices are already running")
		assert.Empty(t, h.backend.shutdown)
	})

	t.Run("does not boot when the idle device cannot be stopped", func(t *testing.T) {
		h := newHarness(t, map[string]string{"Other": "emulator-5554"})
		bootAndRelease(t, h, "A")
		h.backend.shutdownErr = errors.New("emulator hung")

		_, err := h.a.Acquire(ctx, req(bob, "C"))

		require.ErrorContains(t, err, "emulator hung")
		assert.Equal(t, []string{"A"}, h.backend.booted)
		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.Empty(t, st.Leases)
	})

	t.Run("counts a device that is still booting toward max_running", func(t *testing.T) {
		h := newHarness(t, map[string]string{"Other": "emulator-5554"})
		require.NoError(t, h.a.Store.Update(ctx, func(st *State) error {
			l := h.a.newLease("android", "API36", "", bob)
			l.Booting = true
			l.Booter = &self
			st.Leases = append(st.Leases, l)
			return nil
		}))

		_, err := h.a.Acquire(ctx, req(alice, "API31"))

		require.ErrorContains(t, err, "2 android devices are already running")
	})

	t.Run("boots the next candidate when the first one cannot boot", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		h.backend.broken = map[string]bool{"A": true}

		l, err := h.a.Acquire(ctx, req(alice, "A", "B"))

		require.NoError(t, err)
		assert.Equal(t, "B", l.DeviceID)
	})

	t.Run("reclaims a reservation whose booting process has exited and lets idle stop handle the device", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		booter := Owner{PID: 400, StartedAt: t0}
		require.NoError(t, h.a.Store.Update(ctx, func(st *State) error {
			l := h.a.newLease("android", "API36", "", alice)
			l.Booting, l.Booter = true, &booter
			st.Leases = append(st.Leases, l)
			return nil
		}))
		// 起動していた devlease は終わっているが、エミュレータは起動を続けて立ち上がった
		h.backend.running["API36"] = "emulator-5554"

		l, err := h.a.Acquire(ctx, req(bob, "API36"))

		require.NoError(t, err)
		assert.Equal(t, bob, l.Owner)
		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.True(t, st.Devices["android:API36"].BootedByDevlease)
	})

	t.Run("removes the reservation when the boot fails", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		h.backend.bootErr = errors.New("emulator crashed")

		_, err := h.a.Acquire(ctx, req(alice, "API36"))

		require.ErrorContains(t, err, "emulator crashed")
		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.Empty(t, st.Leases)
		// 起動に失敗しても動き続けているかもしれない端末を、idle_timeout のあとに止められるようにする
		assert.True(t, st.Devices["android:API36"].BootedByDevlease)
	})

	t.Run("prints the waiting reason only when it changes", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		_, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		var log strings.Builder
		h.a.Log = &log
		r := req(bob, "API36")
		r.Wait = time.Hour
		waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()

		_, err = h.a.Acquire(waitCtx, r)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, "waiting: the matching devices are all leased\n", log.String())
	})

	t.Run("waits until the device is returned", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		held, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		go func() {
			time.Sleep(20 * time.Millisecond)
			_ = h.a.Release(ctx, held.ID)
		}()

		r := req(bob, "API36")
		r.Wait = time.Hour
		// 待つ間に時計が進まないよう、期限の判定は h.now（固定）で行う
		l, err := h.a.Acquire(ctx, r)

		require.NoError(t, err)
		assert.Equal(t, bob, l.Owner)
	})
}

func TestReap(t *testing.T) {
	ctx := context.Background()

	t.Run("reclaims a lease whose owner process has exited", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		_, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		delete(h.procs, alice.PID)

		l, err := h.a.Acquire(ctx, req(bob, "API36"))

		require.NoError(t, err)
		assert.Equal(t, bob, l.Owner)
	})

	t.Run("reclaims a lease whose owner PID was reused by another process", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		_, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		h.procs[alice.PID] = t0

		_, err = h.a.Acquire(ctx, req(bob, "API36"))

		require.NoError(t, err)
	})

	t.Run("reclaims an expired lease", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		_, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		h.now = t0.Add(2 * time.Hour)

		_, err = h.a.Acquire(ctx, req(bob, "API36"))

		require.NoError(t, err)
	})

	t.Run("cleans up a reclaimed lease outside the lock", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		var cleaned []string
		h.a.Cleanup = func(l Lease) { cleaned = append(cleaned, l.ID) }
		l, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		delete(h.procs, alice.PID)

		_, err = h.a.Acquire(ctx, req(bob, "API36"))

		require.NoError(t, err)
		assert.Equal(t, []string{l.ID}, cleaned)
	})

	t.Run("tells the caller to borrow again when releasing a reclaimed lease", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		l, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		delete(h.procs, alice.PID)
		_, err = h.a.Acquire(ctx, req(bob, "API36"))
		require.NoError(t, err)

		err = h.a.Release(ctx, l.ID)

		require.ErrorIs(t, err, ErrNotLeased)
	})

	t.Run("extends the expiry on renew", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		l, err := h.a.Acquire(ctx, req(alice, "API36"))
		require.NoError(t, err)
		h.now = t0.Add(time.Hour)

		l, err = h.a.Renew(ctx, l.ID)

		require.NoError(t, err)
		assert.Equal(t, t0.Add(3*time.Hour), l.ExpiresAt)
	})
}

func TestStopIdle(t *testing.T) {
	ctx := context.Background()

	t.Run("stops a device devlease booted after the idle timeout", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		bootAndRelease(t, h, "API36")
		h.now = t0.Add(15 * time.Minute)

		require.NoError(t, h.a.StopIdle(ctx))

		assert.Equal(t, []string{"API36"}, h.backend.shutdown)
		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.Empty(t, st.Leases)
		assert.False(t, st.Devices["android:API36"].BootedByDevlease)
	})

	t.Run("keeps a device devlease booted before the idle timeout", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		bootAndRelease(t, h, "API36")
		h.now = t0.Add(14 * time.Minute)

		require.NoError(t, h.a.StopIdle(ctx))

		assert.Empty(t, h.backend.shutdown)
	})

	t.Run("does not fail when a device cannot be stopped", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		bootAndRelease(t, h, "API36")
		h.backend.shutdownErr = errors.New("emulator hung")
		h.now = t0.Add(time.Hour)

		require.NoError(t, h.a.StopIdle(ctx))

		st, err := h.a.Store.Read(ctx)
		require.NoError(t, err)
		assert.Empty(t, st.Leases)
	})

	t.Run("never stops a device started by hand", func(t *testing.T) {
		h := newHarness(t, map[string]string{"API36": "emulator-5554"})
		bootAndRelease(t, h, "API36")
		h.now = t0.Add(time.Hour)

		require.NoError(t, h.a.StopIdle(ctx))

		assert.Empty(t, h.backend.shutdown)
	})

	t.Run("forgets that devlease booted a device once it was stopped by hand", func(t *testing.T) {
		h := newHarness(t, map[string]string{})
		bootAndRelease(t, h, "API36")
		delete(h.backend.running, "API36")

		require.NoError(t, h.a.StopIdle(ctx))
		// 手で起動し直された端末は、devlease が止めてはいけない
		h.backend.running["API36"] = "emulator-5554"
		h.now = t0.Add(time.Hour)
		require.NoError(t, h.a.StopIdle(ctx))

		assert.Empty(t, h.backend.shutdown)
	})
}

func TestAssignWDAPort(t *testing.T) {
	ctx := context.Background()

	t.Run("picks the smallest port no other lease uses", func(t *testing.T) {
		h := newHarness(t, map[string]string{"A": "", "B": ""})
		la, err := h.a.Acquire(ctx, req(alice, "A"))
		require.NoError(t, err)
		lb, err := h.a.Acquire(ctx, req(bob, "B"))
		require.NoError(t, err)

		pa, err := h.a.AssignWDAPort(ctx, la.ID, 8100, 8101)
		require.NoError(t, err)
		pb, err := h.a.AssignWDAPort(ctx, lb.ID, 8100, 8101)
		require.NoError(t, err)

		assert.Equal(t, []int{8100, 8101}, []int{pa, pb})
	})

	t.Run("fails when every port in the range is in use", func(t *testing.T) {
		h := newHarness(t, map[string]string{"A": "", "B": ""})
		la, err := h.a.Acquire(ctx, req(alice, "A"))
		require.NoError(t, err)
		lb, err := h.a.Acquire(ctx, req(bob, "B"))
		require.NoError(t, err)
		_, err = h.a.AssignWDAPort(ctx, la.ID, 8100, 8100)
		require.NoError(t, err)

		_, err = h.a.AssignWDAPort(ctx, lb.ID, 8100, 8100)

		require.ErrorContains(t, err, "wda_port_range")
	})
}
