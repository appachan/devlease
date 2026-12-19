// Package owner は、貸し出しの持ち主になるプロセスを決め、生きているかを確かめる。
package owner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/appachan/devlease/pkg/lease"
)

// sessionEnv は、Claude Code が Bash に渡すセッションの ID。resume したセッションに同じ端末を優先して貸すために使う。
const sessionEnv = "CLAUDE_CODE_SESSION_ID"

// ownerName は、持ち主にするプロセスの argv[0] の basename。
// claude の実体はバージョン番号の名前のファイル（.../versions/2.1.345 など）なので、プロセス名（p_comm）では見分けられない。
const ownerName = "claude"

// proc は、プロセス 1 つの情報。
type proc struct {
	ppid      int
	comm      string
	startedAt time.Time
}

// Procs は、カーネルからプロセスの情報を読む。lease.ProcessChecker を満たす。
type Procs struct{}

func (Procs) StartedAt(pid int) (time.Time, bool, error) {
	p, ok, err := lookup(pid)
	return p.startedAt, ok, err
}

func lookup(pid int) (proc, bool, error) {
	if pid <= 0 {
		return proc{}, false, nil
	}
	// プロセスが無いとき、カーネルはエラーではなく長さ 0 の結果を返す。
	// SysctlKinfoProc はそれを EIO にしてしまうので、先に長さを確かめる
	raw, err := unix.SysctlRaw("kern.proc.pid", pid)
	if err != nil {
		return proc{}, false, fmt.Errorf("cannot read information about process %d: %w", pid, err)
	}
	if len(raw) == 0 {
		return proc{}, false, nil
	}
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return proc{}, false, fmt.Errorf("cannot read information about process %d: %w", pid, err)
	}
	tv := k.Proc.P_starttime
	return proc{
		ppid:      int(k.Eproc.Ppid),
		comm:      unix.ByteSliceToString(k.Proc.P_comm[:]),
		startedAt: time.Unix(int64(tv.Sec), int64(tv.Usec)*1000),
	}, true, nil
}

// argv0 は、pid のプロセスの argv[0] を返す。読めないプロセス（他のユーザーのものなど）では空を返す。
func argv0(pid int) (string, error) {
	// kern.procargs2 は、argc（4 バイト）、実行ファイルのパス、NUL の詰め物、argv[0]、… の順に並ぶ
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EPERM) {
			return "", nil
		}
		return "", fmt.Errorf("cannot read the arguments of process %d: %w", pid, err)
	}
	if len(raw) < 4 {
		return "", nil
	}
	rest := raw[4:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return "", nil
	}
	rest = bytes.TrimLeft(rest[i:], "\x00")
	if j := bytes.IndexByte(rest, 0); j >= 0 {
		rest = rest[:j]
	}
	return string(rest), nil
}

// Find は、呼び出し元の親を辿って claude のプロセスを探し、持ち主にする。
// 見つからなければ、呼び出し元のセッションの先頭のプロセス（ターミナルや pane のシェル）を持ち主にする。
// 直接の親にしないのは、$(devlease acquire ...) のようなサブシェルから呼ばれると、親がすぐに終わって回収されてしまうため。
func Find() (lease.Owner, error) {
	sessionID := os.Getenv(sessionEnv)
	for pid := os.Getppid(); pid > 1; {
		p, ok, err := lookup(pid)
		if err != nil {
			return lease.Owner{}, err
		}
		if !ok {
			break
		}
		argv0, err := argv0(pid)
		if err != nil {
			return lease.Owner{}, err
		}
		if filepath.Base(argv0) == ownerName {
			return lease.Owner{PID: pid, StartedAt: p.startedAt, SessionID: sessionID}, nil
		}
		pid = p.ppid
	}
	sid, err := unix.Getsid(0)
	if err != nil {
		return lease.Owner{}, fmt.Errorf("cannot determine the terminal session of the caller: %w", err)
	}
	p, ok, err := lookup(sid)
	if err != nil {
		return lease.Owner{}, err
	}
	if !ok {
		return lease.Owner{}, fmt.Errorf("the leader process %d of the caller's terminal session was not found", sid)
	}
	return lease.Owner{PID: sid, StartedAt: p.startedAt, SessionID: sessionID}, nil
}

// Self は、devlease 自身を持ち主にする。端末を止める間だけ借りておくときに使う。
func Self() (lease.Owner, error) {
	pid := os.Getpid()
	p, ok, err := lookup(pid)
	if err != nil {
		return lease.Owner{}, err
	}
	if !ok {
		return lease.Owner{}, fmt.Errorf("devlease's own process %d was not found", pid)
	}
	return lease.Owner{PID: pid, StartedAt: p.startedAt}, nil
}

// Command は、pid のプロセスの名前を返す。プロセスが無ければ ok が false になる。
// 記録した PID のプロセスを止める前に、PID が使い回されていないかを確かめるのに使う。
func Command(pid int) (string, bool, error) {
	p, ok, err := lookup(pid)
	return p.comm, ok, err
}
