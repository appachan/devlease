package system

import (
	"fmt"
	"os"
	"path/filepath"
)

// AtomicWrite は、同じディレクトリの一時ファイルに書いてから rename で置き換える。
// 書き込みの途中で落ちても、path には書き込み前か後の内容しか残らない。
// 親ディレクトリが無ければ 0700 で作り、ファイルは 0600 にする。
func AtomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot create the directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".devlease-tmp-*")
	if err != nil {
		return fmt.Errorf("cannot create a temporary file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("cannot set permissions on the temporary file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("cannot write the temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cannot close the temporary file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cannot replace the file with the temporary file: %w", err)
	}
	return nil
}
