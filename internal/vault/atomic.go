package vault

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// EnsureDir0700 creates dir (and parents) with mode 0700 and explicitly tightens dir's mode to 0700.
func EnsureDir0700(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// WriteFileAtomic0600 writes data to path atomically with 0600 permissions inside a 0700 directory:
// temp file in same directory -> Chmod(0600) -> Write -> Sync -> Close -> Rename -> best-effort dir Sync.
func WriteFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := EnsureDir0700(dir); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	renamed = true

	syncDirBestEffort(dir)
	return nil
}

// WriteFileExclusive0600 writes a new 0600 file atomically without overwriting an existing target.
// Returns os.ErrExist if path already exists.
func WriteFileExclusive0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := EnsureDir0700(dir); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Link(tmpPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		// Fallback for filesystems that disallow hard links.
		f, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if openErr != nil {
			return openErr
		}
		if chmodErr := f.Chmod(0o600); chmodErr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return chmodErr
		}
		if _, wErr := f.Write(data); wErr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return wErr
		}
		if sErr := f.Sync(); sErr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return sErr
		}
		if cErr := f.Close(); cErr != nil {
			_ = os.Remove(path)
			return cErr
		}
	}

	syncDirBestEffort(dir)
	return nil
}

func syncDirBestEffort(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// ZeroBytes overwrites b in-place with zeros to minimize secret residency in memory.
func ZeroBytes(b []byte) {
	if len(b) == 0 {
		return
	}
	clear(b)
	runtime.KeepAlive(b)
}
