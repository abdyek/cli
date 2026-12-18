package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// The files of the project directory that the CLI and the Umono runtime
// share. Their names and rules are a contract between versions.
const (
	// lockName is the file whose flock guards the critical section of an
	// update: the rehearsal, the replacement of the files and the marker.
	lockName = ".update-lock"
	// pendingName is the marker of an update that is not confirmed yet: the
	// new binary is on disk and waits for the site to restart.
	pendingName = ".update-pending"
)

var (
	// ErrUpdateLocked is returned when another process, the site's automatic
	// update, holds the update lock of the project.
	ErrUpdateLocked = errors.New("the site is applying an automatic update; run the command again later")
	// ErrRestartPending is returned when the project has an update that waits
	// for the site to restart.
	ErrRestartPending = errors.New("an upgrade is waiting for the site to restart; restart Umono first, for example with umono restart, and run the command again")
)

// lockUpdate takes the update lock of projectDir, a flock on its
// .update-lock, without waiting. A lock that another process holds is
// ErrUpdateLocked. The returned function releases the lock. The file is not
// removed: the operating system releases the lock of a process that dies.
func lockUpdate(projectDir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(projectDir, lockName), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("failed to open %s: %w", lockName, err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrUpdateLocked
		}
		return nil, fmt.Errorf("failed to lock %s: %w", lockName, err)
	}

	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// checkPending returns ErrRestartPending when projectDir has an
// .update-pending.
func checkPending(projectDir string) error {
	_, err := os.Stat(filepath.Join(projectDir, pendingName))
	switch {
	case err == nil:
		return ErrRestartPending
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("failed to check %s: %w", pendingName, err)
	}
}
