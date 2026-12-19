// Package system は、外部コマンドの実行とファイルの書き込みの道具をまとめる。
package system

//go:generate go tool mockgen -source=executor.go -destination=executor_mock.go -package=system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Executor は外部コマンドを実行する。テストでは mockgen の偽物に差し替える。
type Executor interface {
	// Run はコマンドを実行し、終わるまで待って stdout を返す。
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	// Start はコマンドを親から切り離して起動し、終わりを待たずに PID を返す。
	// devlease が終わっても動き続けるエミュレータや WDA に使う。出力は logPath に書く。
	// env は、devlease の環境変数に足す値（"KEY=value"）。
	Start(name string, args []string, env []string, logPath string) (int, error)
}

// ExecExecutor は os/exec で外部コマンドを実行する。
type ExecExecutor struct{}

func (ExecExecutor) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%s not found. Check PATH: %w", name, err)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out, fmt.Errorf("%s %s failed with exit code %d: %s: %w", name, strings.Join(args, " "), exitErr.ExitCode(), strings.TrimSpace(stderr.String()), err)
	}
	return out, fmt.Errorf("cannot run %s: %w", name, err)
}

func (ExecExecutor) Start(name string, args []string, env []string, logPath string) (int, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return 0, fmt.Errorf("cannot create the log directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("cannot open the log file: %w", err)
	}
	defer func() { _ = logFile.Close() }()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// 新しいセッションにして、devlease や呼び出し元のシェルが終わっても止まらないようにする
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return 0, fmt.Errorf("%s not found. Check PATH: %w", name, err)
		}
		return 0, fmt.Errorf("cannot start %s: %w", name, err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Process.Release(); err != nil {
		return 0, fmt.Errorf("cannot detach from the %s process: %w", name, err)
	}
	return pid, nil
}
