package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const (
	// lockTimeout は、ロックを待つ時間の上限。ロックの中では端末を起動しないので、長くは持たれない。
	lockTimeout    = 30 * time.Second
	lockRetryDelay = 100 * time.Millisecond
)

// WithLock は、lockPath のファイルロックを取ってから fn を呼ぶ。別のプロセスとの間でも排他になる。
func WithLock(ctx context.Context, lockPath string, fn func() error) error {
	ctx, cancel := context.WithTimeout(ctx, lockTimeout)
	defer cancel()

	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return fmt.Errorf("cannot create the lock file directory: %w", err)
	}
	if err := ensurePrivateRegularFile(lockPath); err != nil {
		return fmt.Errorf("cannot prepare the lock file: %w", err)
	}
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLockContext(ctx, lockRetryDelay)
	if err != nil {
		return fmt.Errorf("cannot acquire the lock (waited %s): %w", lockTimeout, err)
	}
	if !locked {
		return errors.New("cannot acquire the lock")
	}
	defer func() { _ = fileLock.Unlock() }()
	return fn()
}

// ensurePrivateRegularFile は、path を 0600 の通常のファイルとして用意する。symlink は拒否する。
func ensurePrivateRegularFile(path string) error {
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		return os.Chmod(path, 0o600)
	case os.IsNotExist(err):
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if os.IsExist(err) {
				return ensurePrivateRegularFile(path)
			}
			return err
		}
		return f.Close()
	default:
		return err
	}
}
