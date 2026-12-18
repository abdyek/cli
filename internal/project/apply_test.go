package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/cli/internal/download/downloadtest"
)

// versionedManifest is the umono.json of a project on Umono 0.8.0.
const versionedManifest = `{"version": "0.8.0", "min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`

// readPending returns the fields of the .update-pending of dir.
func readPending(t *testing.T, dir string) map[string]any {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(dir, pendingName))), &fields); err != nil {
		t.Fatalf("parse %s: %v", pendingName, err)
	}
	return fields
}

// assertNoFile fails the test when dir has the file name.
func assertNoFile(t *testing.T, dir, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Stat %s: err = %v, want fs.ErrNotExist", name, err)
	}
}

// failRename makes renameFile fail for every destination whose base name is
// name, until the end of the test.
func failRename(t *testing.T, name string) {
	t.Helper()
	original := renameFile
	renameFile = func(oldpath, newpath string) error {
		if filepath.Base(newpath) == name {
			return errors.New("rename refused by the test")
		}
		return original(oldpath, newpath)
	}
	t.Cleanup(func() { renameFile = original })
}

func TestUpgradeWithKeepsThePreviousVersionAndWritesTheMarker(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
	dir := rehearsalProject(t)

	if _, err := UpgradeWith(fakeClient(t, srv), dir, false); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}

	if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
		t.Errorf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono.json")), string(releaseFiles("0.0.0")["umono.json"]); got != want {
		t.Errorf("umono.json content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, previousBinaryName)), "old binary"; got != want {
		t.Errorf("%s content = %q, want %q", previousBinaryName, got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, previousManifestName)), rehearsalManifest; got != want {
		t.Errorf("%s content = %q, want %q", previousManifestName, got, want)
	}
	info, err := os.Stat(filepath.Join(dir, previousBinaryName))
	if err != nil {
		t.Fatalf("os.Stat %s: %v", previousBinaryName, err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("%s mode = %v, want it executable", previousBinaryName, info.Mode())
	}

	if got, want := readFile(t, filepath.Join(dir, pendingName)), `{"version":"0.9.0"}`; got != want {
		t.Errorf("%s content = %q, want %q", pendingName, got, want)
	}

	for _, name := range []string{"umono.backup", "umono.json.new", previousBinaryName + ".tmp", previousManifestName + ".tmp", pendingName + ".tmp", cliDir} {
		assertNoFile(t, dir, name)
	}
}

func TestUpgradeWithMarksAThemeBreak(t *testing.T) {
	tests := []struct {
		name            string
		allowThemeBreak bool
		want            map[string]any
	}{
		{
			name:            "with --allow-theme-break",
			allowThemeBreak: true,
			want:            map[string]any{"version": "0.9.0", "allow_theme_break": true},
		},
		{
			name:            "without the flag",
			allowThemeBreak: false,
			want:            map[string]any{"version": "0.9.0"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
			dir := rehearsalProject(t)

			if _, err := UpgradeWith(fakeClient(t, srv), dir, tc.allowThemeBreak); err != nil {
				t.Fatalf("UpgradeWith: %v", err)
			}

			got := readPending(t, dir)
			if len(got) != len(tc.want) {
				t.Fatalf("%s = %v, want %v", pendingName, got, tc.want)
			}
			for key, value := range tc.want {
				if got[key] != value {
					t.Fatalf("%s = %v, want %v", pendingName, got, tc.want)
				}
			}
		})
	}
}

func TestUpgradeWithReplacesThePreviousVersionOfAnEarlierUpgrade(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
	dir := rehearsalProject(t)
	writeFiles(t, dir, map[string]string{
		previousBinaryName:   "older binary",
		previousManifestName: "older umono.json",
	})

	if _, err := UpgradeWith(fakeClient(t, srv), dir, false); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}

	if got, want := readFile(t, filepath.Join(dir, previousBinaryName)), "old binary"; got != want {
		t.Errorf("%s content = %q, want %q", previousBinaryName, got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, previousManifestName)), rehearsalManifest; got != want {
		t.Errorf("%s content = %q, want %q", previousManifestName, got, want)
	}
}

func TestUpgradeWithPutsTheOldFilesBackWhenOneCannotBeWritten(t *testing.T) {
	tests := []struct {
		name    string
		failOn  string
		earlier map[string]string // files of an earlier upgrade
	}{
		{
			name:   "umono.json cannot be replaced",
			failOn: "umono.json",
		},
		{
			name:    "umono.json cannot be replaced after an earlier upgrade",
			failOn:  "umono.json",
			earlier: map[string]string{previousBinaryName: "older binary", previousManifestName: "older umono.json"},
		},
		{
			name:   "the marker cannot be written",
			failOn: pendingName,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
			dir := rehearsalProject(t)
			writeFiles(t, dir, tc.earlier)
			before := snapshot(t, dir)
			failRename(t, tc.failOn)

			upgraded, err := UpgradeWith(fakeClient(t, srv), dir, false)
			if err == nil {
				t.Fatalf("UpgradeWith returned nil error, want non-nil")
			}
			if !strings.Contains(err.Error(), "rename refused by the test") {
				t.Fatalf("err = %v, want it to contain %q", err, "rename refused by the test")
			}
			if upgraded {
				t.Fatalf("upgraded = true, want false")
			}
			assertSnapshot(t, dir, before)
		})
	}
}

func TestUpgradeTellsToRestart(t *testing.T) {
	tests := []struct {
		name            string
		manifest        string
		wantRestart     bool
		wantUnversioned bool
	}{
		{
			name:            "project without a version",
			manifest:        rehearsalManifest,
			wantRestart:     true,
			wantUnversioned: true,
		},
		{
			name:            "project with a version",
			manifest:        versionedManifest,
			wantRestart:     true,
			wantUnversioned: false,
		},
		{
			name:            "project that is up to date",
			manifest:        `{"version": "0.9.0", "min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`,
			wantRestart:     false,
			wantUnversioned: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{
				"umono":      "old binary",
				"umono.json": tc.manifest,
			})

			var out bytes.Buffer
			if _, err := upgrade(fakeClient(t, srv), dir, false, &out); err != nil {
				t.Fatalf("upgrade: %v", err)
			}

			if got := strings.Contains(out.String(), restartNotice); got != tc.wantRestart {
				t.Errorf("output = %q, contains the restart notice: %v, want %v", out.String(), got, tc.wantRestart)
			}
			if got := strings.Contains(out.String(), unversionedNotice); got != tc.wantUnversioned {
				t.Errorf("output = %q, contains the notice of a project without a version: %v, want %v", out.String(), got, tc.wantUnversioned)
			}
			if tc.wantRestart && tc.wantUnversioned {
				if strings.Index(out.String(), unversionedNotice) < strings.Index(out.String(), restartNotice) {
					t.Errorf("output = %q, want the notice of a project without a version after the restart notice", out.String())
				}
			}
		})
	}
}
