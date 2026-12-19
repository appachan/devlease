// Package lease は、端末の貸し出しの記録を、ロックをかけたファイルで管理する。
package lease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/appachan/devlease/pkg/system"
)

// State は状態ファイルの中身。端末が起動しているかどうかは持たず、毎回 OS に聞く。
type State struct {
	Leases []Lease `json:"leases"`
	// Devices は、端末ごとの記録。キーは DeviceKey(platform, id)。
	Devices map[string]DeviceRecord `json:"devices"`
}

// Lease は貸し出し 1 件。
type Lease struct {
	ID       string `json:"id"`
	Platform string `json:"platform"`
	DeviceID string `json:"device_id"`
	// Serial は、Android の adb の serial（emulator-5554 など）。iOS では空。
	Serial     string    `json:"serial,omitempty"`
	Owner      Owner     `json:"owner"`
	AcquiredAt time.Time `json:"acquired_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	// Booting は、端末を起動している途中の予約であることを表す。起動が終わると false になる。
	Booting bool `json:"booting,omitempty"`
	// Booter は、起動している devlease のプロセス。起動の途中で devlease が終わったら、予約を回収するのに使う。
	Booter  *Owner `json:"booter,omitempty"`
	WDAPort int    `json:"wda_port,omitempty"`
	WDAPID  int    `json:"wda_pid,omitempty"`
}

// Owner は貸し出しの持ち主。
type Owner struct {
	PID int `json:"pid"`
	// StartedAt は PID のプロセスの開始時刻。PID が使い回されたときに取り違えないために持つ。
	StartedAt time.Time `json:"started_at"`
	SessionID string    `json:"session_id,omitempty"`
}

// DeviceRecord は端末ごとの記録。
type DeviceRecord struct {
	// BootedByDevlease は、devlease が起動した端末であることを表す。devlease が止めるのはこの端末だけ。
	BootedByDevlease bool      `json:"booted_by_devlease,omitempty"`
	LastReleasedAt   time.Time `json:"last_released_at,omitzero"`
	// LastSessionID は、最後に借りたセッション。resume したセッションに同じ端末を優先して貸すために持つ。
	LastSessionID string `json:"last_session_id,omitempty"`
}

// Store は状態ファイルを読み書きする。
type Store struct {
	dir string
}

// NewStore は dir に状態ファイルとロックファイルを置く Store を返す。
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

// DefaultDir は状態ファイルの置き場所。XDG_STATE_HOME があればその下、無ければ ~/.local/state/devlease。
func DefaultDir() (string, error) {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "devlease"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine the home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "devlease"), nil
}

func (s *Store) statePath() string { return filepath.Join(s.dir, "leases.json") }
func (s *Store) lockPath() string  { return filepath.Join(s.dir, "leases.lock") }

// Update は、ロックを取って状態を読み、fn に渡す。fn がエラーを返さなければ書き戻す。
func (s *Store) Update(ctx context.Context, fn func(*State) error) error {
	return system.WithLock(ctx, s.lockPath(), func() error {
		st, err := s.load()
		if err != nil {
			return err
		}
		if err := fn(st); err != nil {
			return err
		}
		return s.save(st)
	})
}

// Read は、ロックを取って状態を読む。書き戻さない。
func (s *Store) Read(ctx context.Context) (*State, error) {
	var st *State
	err := system.WithLock(ctx, s.lockPath(), func() error {
		var err error
		st, err = s.load()
		return err
	})
	return st, err
}

func (s *Store) load() (*State, error) {
	b, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return &State{Devices: map[string]DeviceRecord{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the state file: %w", err)
	}
	st := &State{}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("the state file %s is corrupt: %w", s.statePath(), err)
	}
	if st.Devices == nil {
		st.Devices = map[string]DeviceRecord{}
	}
	return st, nil
}

func (s *Store) save(st *State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("cannot encode the state as JSON: %w", err)
	}
	return system.AtomicWrite(s.statePath(), append(b, '\n'))
}

// DeviceKey は、State.Devices のキー。
func DeviceKey(platform, deviceID string) string { return platform + ":" + deviceID }

// editDevice は、端末の記録を fn で書き換える。
func (st *State) editDevice(platform, deviceID string, fn func(*DeviceRecord)) {
	rec := st.Devices[DeviceKey(platform, deviceID)]
	fn(&rec)
	st.Devices[DeviceKey(platform, deviceID)] = rec
}

// index は、ID の貸し出しの位置を返す。無ければ ErrNotLeased を返す。
func (st *State) index(id string) (int, error) {
	i := slices.IndexFunc(st.Leases, func(l Lease) bool { return l.ID == id })
	if i < 0 {
		return 0, ErrNotLeased
	}
	return i, nil
}

// LeaseOn は、端末を借りている貸し出しを返す。
func (st *State) LeaseOn(platform, deviceID string) (Lease, bool) {
	i := slices.IndexFunc(st.Leases, func(l Lease) bool { return l.Platform == platform && l.DeviceID == deviceID })
	if i < 0 {
		return Lease{}, false
	}
	return st.Leases[i], true
}
