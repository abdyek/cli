package project

import (
	"encoding/json"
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

// pendingMarker is the JSON of .update-pending that umono upgrade writes.
// The runtime adds attempted and backup_taken to it.
type pendingMarker struct {
	// Version is the version of the new release without a leading "v", as
	// in umono.json.
	Version string `json:"version"`
	// AllowThemeBreak is true when umono upgrade ran with
	// --allow-theme-break. The field is left out otherwise.
	AllowThemeBreak bool `json:"allow_theme_break,omitempty"`
}

// writePending writes marker to .update-pending of projectDir. It is written
// to a temporary file first and renamed into place, so the marker is never
// seen half written.
func writePending(projectDir string, marker pendingMarker) error {
	data, err := json.Marshal(marker)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", pendingName, err)
	}

	path := filepath.Join(projectDir, pendingName)
	tmp := path + ".tmp"

	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", pendingName, err)
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = renameFile(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("failed to write %s: %w", pendingName, err)
	}

	return nil
}
