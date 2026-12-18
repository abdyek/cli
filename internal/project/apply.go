package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/umono-cms/cli/internal/umonoproject"
)

// The names that umono upgrade keeps the binary and umono.json it replaces
// under. The runtime knows them: it puts them back when the new version does
// not start.
const (
	previousBinaryName   = "umono.previous"
	previousManifestName = "umono.json.previous"
)

// renameFile renames a file. A test replaces it to make one rename fail.
var renameFile = os.Rename

// applyRelease installs the release extracted to releaseDir into projectDir
// and writes the marker of the unconfirmed update, .update-pending, with
// marker.
//
// The binary and umono.json of the release are renamed into place, not
// copied, so the project's binary is always a whole binary: the old one or
// the new one. The binary and umono.json that were in place are kept as
// umono.previous and umono.json.previous, which replace those of an earlier
// upgrade. Before anything is replaced they are linked (copied where the file
// system has no hard links) to temporary names next to them.
//
// The binary and umono.json change together. If either cannot be replaced,
// or the previous files or the marker cannot be written, the old binary and
// umono.json are put back and no marker is written. Nothing changes when the
// release lacks the binary or umono.json.
func applyRelease(projectDir, releaseDir string, marker pendingMarker) error {
	binaryPath := findBinaryPath(projectDir)
	if binaryPath == "" {
		return fmt.Errorf("no Umono binary found in %s", projectDir)
	}
	newBinaryPath := findBinaryPath(releaseDir)
	if newBinaryPath == "" {
		return fmt.Errorf("no binary found in downloaded release")
	}
	if _, err := umonoproject.Detect(releaseDir); err != nil {
		return fmt.Errorf("downloaded release has no valid umono.json: %w", err)
	}

	manifestPath := filepath.Join(projectDir, "umono.json")
	newManifestPath := filepath.Join(releaseDir, "umono.json")
	previousBinary := filepath.Join(projectDir, previousBinaryName)
	previousManifest := filepath.Join(projectDir, previousManifestName)
	keptBinary := previousBinary + ".tmp"
	keptManifest := previousManifest + ".tmp"
	defer os.Remove(keptBinary)
	defer os.Remove(keptManifest)

	if err := linkOrCopy(binaryPath, keptBinary); err != nil {
		return fmt.Errorf("failed to keep the existing binary: %w", err)
	}
	if err := linkOrCopy(manifestPath, keptManifest); err != nil {
		return fmt.Errorf("failed to keep the existing umono.json: %w", err)
	}

	if err := renameFile(newBinaryPath, binaryPath); err != nil {
		return fmt.Errorf("failed to install new binary: %w", err)
	}

	if err := renameFile(newManifestPath, manifestPath); err != nil {
		return putBack(fmt.Errorf("failed to install umono.json: %w", err), keptBinary, binaryPath, "", "")
	}

	if err := renameFile(keptBinary, previousBinary); err != nil {
		return putBack(fmt.Errorf("failed to keep the existing binary as %s: %w", previousBinaryName, err), keptBinary, binaryPath, keptManifest, manifestPath)
	}

	if err := renameFile(keptManifest, previousManifest); err != nil {
		return putBack(fmt.Errorf("failed to keep the existing umono.json as %s: %w", previousManifestName, err), previousBinary, binaryPath, keptManifest, manifestPath)
	}

	if err := writePending(projectDir, marker); err != nil {
		return putBack(err, previousBinary, binaryPath, previousManifest, manifestPath)
	}

	return nil
}

// putBack renames oldBinary back to binaryPath and, when oldManifest is not
// "", oldManifest back to manifestPath. It returns cause, joined with the
// errors of putting them back.
func putBack(cause error, oldBinary, binaryPath, oldManifest, manifestPath string) error {
	errs := []error{cause}
	if err := renameFile(oldBinary, binaryPath); err != nil {
		errs = append(errs, fmt.Errorf("failed to put the old binary back: %w", err))
	}
	if oldManifest != "" {
		if err := renameFile(oldManifest, manifestPath); err != nil {
			errs = append(errs, fmt.Errorf("failed to put the old umono.json back: %w", err))
		}
	}
	return errors.Join(errs...)
}

// linkOrCopy makes dst a hard link of src, or a copy of it where the file
// system has no hard links. An existing dst is replaced.
func linkOrCopy(src, dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}
