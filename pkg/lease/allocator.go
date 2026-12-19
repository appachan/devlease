package lease

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Backend は、1 つのプラットフォームの端末を操作する。
type Backend interface {
	// Running は、起動している端末を返す。キーは端末の ID（AVD 名 / UDID）、値は serial（iOS では空）。
	Running(ctx context.Context) (map[string]string, error)
	// Boot は端末を起動し、使えるようになるまで待って serial を返す。
	Boot(ctx context.Context, deviceID string) (string, error)
	// Shutdown は端末を止める。
	Shutdown(ctx context.Context, deviceID string) error
	// Instances は、動いている端末のプロセスごとに端末の ID を返す。台数の上限に使う。
	// Running と違い、設定に無い端末、起動の途中の端末、Xcode が複製したシミュレータも含める。
	Instances(ctx context.Context) ([]string, error)
}

// ProcessChecker は、持ち主のプロセスが生きているかを確かめる。
type ProcessChecker interface {
	// StartedAt は、pid のプロセスの開始時刻を返す。プロセスが無ければ ok が false になる。
	StartedAt(pid int) (startedAt time.Time, ok bool, err error)
}

// Request は貸し出しの要求。
type Request struct {
	Platform string
	// Candidates は、条件に合う端末の ID。設定に書かれた順に並べる。
	Candidates []string
	Owner      Owner
	// Wait は、空きが無いときに待つ時間の上限。0 なら待たない。
	Wait time.Duration
}

// ErrNotLeased は、貸し出しが見つからないときのエラー。持ち主が死んだか期限が切れて回収されたときにも返す。
var ErrNotLeased = errors.New("lease not found. It was probably reclaimed because its owner process exited or it passed its expiry time. To keep using a device, lease one again with devlease acquire")

// Allocator は、割り当ての規則を実装する。
type Allocator struct {
	Store    *Store
	Backends map[string]Backend
	Procs    ProcessChecker
	// MaxRunning は、プラットフォームごとに同時に動かしてよい端末の台数。
	MaxRunning map[string]int
	// Self は、devlease 自身を持ち主にした Owner を返す。端末を止める間だけ借りておくときに使う。
	Self        func() (Owner, error)
	LeaseTTL    time.Duration
	IdleTimeout time.Duration
	// PollInterval は、待っている間に借り直しを試す間隔。
	PollInterval time.Duration
	Now          func() time.Time
	// Cleanup は、返された貸し出しと回収した貸し出しについて、ロックの外で呼ぶ。WDA を止めるのに使う。
	Cleanup func(Lease)
	// Log には、待っている理由など、人やエージェント向けの説明を書く（stderr）。
	Log io.Writer
}

// Acquire は、要求に合う端末を貸す。空きが無ければ Wait の間、PollInterval ごとに試し直す。
func (a *Allocator) Acquire(ctx context.Context, req Request) (Lease, error) {
	backend, ok := a.Backends[req.Platform]
	if !ok {
		return Lease{}, fmt.Errorf("unsupported platform %q", req.Platform)
	}
	if len(req.Candidates) == 0 {
		return Lease{}, errors.New("no registered device matches the filters. Run devlease device candidates to list devices you can register, then devlease device add")
	}
	deadline := a.Now().Add(req.Wait)
	var lastReason string
	for {
		l, evict, reason, err := a.tryAcquire(ctx, backend, req)
		if err != nil {
			return Lease{}, err
		}
		if evict.ID != "" {
			if err := a.stop(ctx, backend, evict); err != nil {
				return Lease{}, errors.Join(err, a.Store.Update(ctx, func(st *State) error {
					st.Leases = slices.DeleteFunc(st.Leases, func(x Lease) bool { return x.ID == l.ID })
					return nil
				}))
			}
			_, _ = fmt.Fprintf(a.Log, "stopped %s, which devlease booted and nobody leased, to stay within max_running\n", evict.DeviceID)
		}
		if l.Booting {
			booted, err := a.boot(ctx, backend, l)
			if err == nil {
				return booted, nil
			}
			// 起動できない端末（削除されたシミュレータなど）があっても、ほかの候補で続ける
			req.Candidates = slices.DeleteFunc(slices.Clone(req.Candidates), func(id string) bool { return id == l.DeviceID })
			if len(req.Candidates) == 0 {
				return Lease{}, err
			}
			_, _ = fmt.Fprintf(a.Log, "%v; trying another matching device\n", err)
			continue
		}
		if l.ID != "" {
			return l, nil
		}
		if !a.Now().Before(deadline) {
			return Lease{}, fmt.Errorf("could not lease a device within --wait (%s). Run devlease status to see who holds each device", reason)
		}
		if reason != lastReason {
			_, _ = fmt.Fprintf(a.Log, "waiting: %s\n", reason)
			lastReason = reason
		}
		select {
		case <-ctx.Done():
			return Lease{}, ctx.Err()
		case <-time.After(a.PollInterval):
		}
	}
}

// tryAcquire は、ロックの中で 1 回だけ割り当てを試す。
// 起動済みの空き端末があれば貸し出しを返す。止まっている端末を起動するなら、Booting を立てた予約を返す。
// 起動の前に止める端末があれば、止める間だけ devlease の名前で借りた貸し出しを evict に返す。
// どれも無ければ、貸し出しの ID を空にして、待つ理由を返す。
func (a *Allocator) tryAcquire(ctx context.Context, backend Backend, req Request) (l, evict Lease, reason string, err error) {
	self, err := a.Self()
	if err != nil {
		return Lease{}, Lease{}, "", err
	}
	err = a.update(ctx, func(st *State, drop func(Lease)) error {
		if err := a.reap(st, drop); err != nil {
			return err
		}
		// 起動や停止の途中の端末を取り違えないよう、ロックの中で OS に聞く
		running, err := backend.Running(ctx)
		if err != nil {
			return err
		}
		var free, stopped []string
		for _, id := range req.Candidates {
			if _, leased := st.LeaseOn(req.Platform, id); leased {
				continue
			}
			if _, ok := running[id]; ok {
				free = append(free, id)
			} else {
				stopped = append(stopped, id)
			}
		}
		if len(free) > 0 {
			id := preferLastSession(st, req, free)
			l = a.newLease(req.Platform, id, running[id], req.Owner)
			st.Leases = append(st.Leases, l)
			st.editDevice(req.Platform, id, func(r *DeviceRecord) { r.LastSessionID = req.Owner.SessionID })
			return nil
		}
		if len(stopped) == 0 {
			reason = "the matching devices are all leased"
			return nil
		}
		// 台数には、設定に無い端末や手で起動した端末も含める。誰が起動してもメモリは使われるため
		instances, err := backend.Instances(ctx)
		if err != nil {
			return err
		}
		counted := slices.Clone(instances)
		for _, l := range st.Leases {
			// 予約してからプロセスが現れるまでの間も数える
			if l.Booting && l.Platform == req.Platform && !slices.Contains(instances, l.DeviceID) {
				counted = append(counted, l.DeviceID+" (booting)")
			}
		}
		if limit := a.MaxRunning[req.Platform]; len(counted) >= limit {
			// devlease が起動して誰も借りていない端末は、次に借りる人のために残しているだけなので、止めて空きを作る
			id, ok := idleBootedDevice(st, req.Platform, running)
			if !ok || len(counted) > limit {
				reason = fmt.Sprintf("%d %s devices are already running (%s), which is the limit (max_running.%s: %d)", len(counted), req.Platform, strings.Join(counted, ", "), req.Platform, limit)
				return nil
			}
			// 止めている間に別のセッションへ貸さないよう、止める間だけ自分の名前で借りておく
			evict = a.newLease(req.Platform, id, running[id], self)
			st.Leases = append(st.Leases, evict)
		}
		l = a.newLease(req.Platform, stopped[0], "", req.Owner)
		l.Booting = true
		l.Booter = &self
		st.Leases = append(st.Leases, l)
		return nil
	})
	return l, evict, reason, err
}

// idleBootedDevice は、devlease が起動して今は誰も借りていない端末のうち、返されてから最も長く経った端末を返す。
func idleBootedDevice(st *State, platform string, running map[string]string) (string, bool) {
	var found string
	var releasedAt time.Time
	for key, rec := range st.Devices {
		id, ok := strings.CutPrefix(key, platform+":")
		if !ok || !rec.BootedByDevlease {
			continue
		}
		if _, isRunning := running[id]; !isRunning {
			continue
		}
		if _, leased := st.LeaseOn(platform, id); leased {
			continue
		}
		if found == "" || rec.LastReleasedAt.Before(releasedAt) {
			found, releasedAt = id, rec.LastReleasedAt
		}
	}
	return found, found != ""
}

// boot は、予約した端末をロックの外で起動し、終わったら予約を貸し出しに変える。
func (a *Allocator) boot(ctx context.Context, backend Backend, l Lease) (Lease, error) {
	serial, bootErr := backend.Boot(ctx, l.DeviceID)
	err := a.Store.Update(ctx, func(st *State) error {
		i, err := st.index(l.ID)
		if err != nil {
			return err
		}
		if bootErr != nil {
			// 起動に失敗しても端末が動き続けていることがある。idle_timeout のあとに止められるよう記録する
			a.release(st, st.Leases[i], func(Lease) {})
			st.editDevice(l.Platform, l.DeviceID, func(r *DeviceRecord) { r.BootedByDevlease = true })
			st.Leases = slices.Delete(st.Leases, i, i+1)
			return nil
		}
		st.Leases[i].Booting = false
		st.Leases[i].Booter = nil
		st.Leases[i].Serial = serial
		l = st.Leases[i]
		st.editDevice(l.Platform, l.DeviceID, func(r *DeviceRecord) {
			r.BootedByDevlease = true
			r.LastSessionID = l.Owner.SessionID
		})
		return nil
	})
	if bootErr != nil {
		return Lease{}, fmt.Errorf("could not boot %s: %w", l.DeviceID, bootErr)
	}
	return l, err
}

// preferLastSession は、同じセッションが直前に借りていた端末があればそれを、無ければ先頭を選ぶ。
// resume したセッションが、起動し直さずに同じ端末で続けられるようにするため。
func preferLastSession(st *State, req Request, free []string) string {
	if req.Owner.SessionID != "" {
		for _, id := range free {
			if st.Devices[DeviceKey(req.Platform, id)].LastSessionID == req.Owner.SessionID {
				return id
			}
		}
	}
	return free[0]
}

func (a *Allocator) newLease(platform, deviceID, serial string, owner Owner) Lease {
	now := a.Now()
	return Lease{
		ID:         newLeaseID(),
		Platform:   platform,
		DeviceID:   deviceID,
		Serial:     serial,
		Owner:      owner,
		AcquiredAt: now,
		ExpiresAt:  now.Add(a.LeaseTTL),
	}
}

func newLeaseID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "l_" + hex.EncodeToString(b)
}

// reap は、持ち主のプロセスが終わった貸し出しと、期限が切れた貸し出しを消す。
func (a *Allocator) reap(st *State, drop func(Lease)) error {
	now := a.Now()
	kept := st.Leases[:0]
	for _, l := range st.Leases {
		alive, err := a.ownerAlive(l.Owner)
		if err != nil {
			return err
		}
		if alive && l.Booting {
			// 起動している devlease が途中で終わった予約。端末は動き出しているかもしれないので、止められるよう記録する
			if alive, err = a.ownerAlive(*l.Booter); err != nil {
				return err
			}
			if !alive {
				st.editDevice(l.Platform, l.DeviceID, func(r *DeviceRecord) { r.BootedByDevlease = true })
			}
		}
		if alive && now.Before(l.ExpiresAt) {
			kept = append(kept, l)
			continue
		}
		a.release(st, l, drop)
	}
	st.Leases = kept
	return nil
}

// release は、返した時刻を端末の記録に残し、後片付けのために drop に渡す。st.Leases からは呼び出し側が消す。
func (a *Allocator) release(st *State, l Lease, drop func(Lease)) {
	st.editDevice(l.Platform, l.DeviceID, func(r *DeviceRecord) { r.LastReleasedAt = a.Now() })
	drop(l)
}

// update は Store.Update を呼び、返したり回収したりした貸し出しの後片付けを、ロックの外で行う。
// fn は、手放した貸し出しを drop に渡す。
func (a *Allocator) update(ctx context.Context, fn func(st *State, drop func(Lease)) error) error {
	var dropped []Lease
	err := a.Store.Update(ctx, func(st *State) error {
		return fn(st, func(l Lease) { dropped = append(dropped, l) })
	})
	if err == nil && a.Cleanup != nil {
		for _, l := range dropped {
			a.Cleanup(l)
		}
	}
	return err
}

func (a *Allocator) ownerAlive(o Owner) (bool, error) {
	startedAt, ok, err := a.Procs.StartedAt(o.PID)
	if err != nil {
		return false, fmt.Errorf("cannot check the owner process %d: %w", o.PID, err)
	}
	// PID が使い回されて、別のプロセスになっていれば、持ち主は終わっている
	return ok && startedAt.Equal(o.StartedAt), nil
}

// Release は貸し出しを返す。
func (a *Allocator) Release(ctx context.Context, id string) error {
	return a.update(ctx, func(st *State, drop func(Lease)) error {
		i, err := st.index(id)
		if err != nil {
			return err
		}
		a.release(st, st.Leases[i], drop)
		st.Leases = slices.Delete(st.Leases, i, i+1)
		return nil
	})
}

// Renew は貸し出しの期限を、今から LeaseTTL 後に延ばす。
func (a *Allocator) Renew(ctx context.Context, id string) (Lease, error) {
	var l Lease
	err := a.update(ctx, func(st *State, drop func(Lease)) error {
		if err := a.reap(st, drop); err != nil {
			return err
		}
		i, err := st.index(id)
		if err != nil {
			return err
		}
		st.Leases[i].ExpiresAt = a.Now().Add(a.LeaseTTL)
		l = st.Leases[i]
		return nil
	})
	return l, err
}

// StopIdle は、devlease が起動した端末のうち、IdleTimeout の間だれも借りていない端末を止める。
// 手で起動した端末は止めない。
func (a *Allocator) StopIdle(ctx context.Context) error {
	st, err := a.Store.Read(ctx)
	if err != nil {
		return err
	}
	booted := map[string]bool{}
	for key, rec := range st.Devices {
		if rec.BootedByDevlease {
			platform, _, _ := strings.Cut(key, ":")
			booted[platform] = true
		}
	}
	for platform, backend := range a.Backends {
		// devlease が起動した端末が無いプラットフォームは、端末の状態を OS に聞くまでもない
		if !booted[platform] {
			continue
		}
		if err := a.stopIdle(ctx, platform, backend); err != nil {
			return err
		}
	}
	return nil
}

func (a *Allocator) stopIdle(ctx context.Context, platform string, backend Backend) error {
	self, err := a.Self()
	if err != nil {
		return err
	}
	var stopping []Lease
	err = a.update(ctx, func(st *State, drop func(Lease)) error {
		if err := a.reap(st, drop); err != nil {
			return err
		}
		running, err := backend.Running(ctx)
		if err != nil {
			return err
		}
		for key, rec := range st.Devices {
			id, ok := strings.CutPrefix(key, platform+":")
			if !ok || !rec.BootedByDevlease {
				continue
			}
			if _, isRunning := running[id]; !isRunning {
				// 手で止められた端末。次に起動したのが手なら、devlease は止めてはいけない
				rec.BootedByDevlease = false
				st.Devices[key] = rec
				continue
			}
			if _, leased := st.LeaseOn(platform, id); leased || a.Now().Sub(rec.LastReleasedAt) < a.IdleTimeout {
				continue
			}
			// 止めている間に別のセッションへ貸さないよう、止める間だけ自分の名前で借りておく
			l := a.newLease(platform, id, running[id], self)
			st.Leases = append(st.Leases, l)
			stopping = append(stopping, l)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, l := range stopping {
		if err := a.stop(ctx, backend, l); err != nil {
			// 止められない端末があっても、借りる・返す・状態を見るといった操作は止めない
			_, _ = fmt.Fprintln(a.Log, err)
			continue
		}
		_, _ = fmt.Fprintf(a.Log, "stopped %s because nobody leased it for %s\n", l.DeviceID, a.IdleTimeout)
	}
	return nil
}

// stop は、止めるために devlease の名前で借りておいた端末を止め、その貸し出しを消す。
func (a *Allocator) stop(ctx context.Context, backend Backend, l Lease) error {
	shutdownErr := backend.Shutdown(ctx, l.DeviceID)
	if err := a.Store.Update(ctx, func(st *State) error {
		st.Leases = slices.DeleteFunc(st.Leases, func(x Lease) bool { return x.ID == l.ID })
		if shutdownErr == nil {
			st.editDevice(l.Platform, l.DeviceID, func(r *DeviceRecord) { r.BootedByDevlease = false })
		}
		return nil
	}); err != nil {
		return err
	}
	if shutdownErr != nil {
		return fmt.Errorf("could not stop %s: %w", l.DeviceID, shutdownErr)
	}
	return nil
}

// AssignWDAPort は、どの貸し出しも使っていないポートを [lo, hi] から選び、貸し出しに記録する。
func (a *Allocator) AssignWDAPort(ctx context.Context, id string, lo, hi int) (int, error) {
	var port int
	err := a.Store.Update(ctx, func(st *State) error {
		i, err := st.index(id)
		if err != nil {
			return err
		}
		for p := lo; p <= hi; p++ {
			if !slices.ContainsFunc(st.Leases, func(l Lease) bool { return l.WDAPort == p }) {
				port = p
				st.Leases[i].WDAPort = p
				return nil
			}
		}
		return fmt.Errorf("all WDA ports %d-%d are in use. Widen ios.wda_port_range in the config", lo, hi)
	})
	return port, err
}

// SetWDAPID は、WDA を動かしている xcodebuild の PID を貸し出しに記録する。返すときと回収のときに止めるため。
func (a *Allocator) SetWDAPID(ctx context.Context, id string, pid int) error {
	return a.Store.Update(ctx, func(st *State) error {
		i, err := st.index(id)
		if err != nil {
			return err
		}
		st.Leases[i].WDAPID = pid
		return nil
	})
}
