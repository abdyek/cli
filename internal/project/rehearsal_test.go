package project

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/umono-cms/cli/internal/download/downloadtest"
)

// rehearsalManifest is the umono.json of the projects of the rehearsal
// tests: a project without themes and without a version.
const rehearsalManifest = `{"min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`

// rehearsalProject writes a project with an old binary and returns its
// directory.
func rehearsalProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"umono":      "old binary",
		"umono.json": rehearsalManifest,
	})
	return dir
}

// releaseWithBinary returns the files of a fake release whose binary is
// binary.
func releaseWithBinary(binary []byte) map[string][]byte {
	files := releaseFiles("0.0.0")
	files["umono"] = binary
	return files
}

// recordingBinary returns a fake binary like downloadtest.Binary that first
// writes its working directory and its arguments to the file rehearsed of
// its working directory.
func recordingBinary(report string, exitCode int) []byte {
	body := strings.TrimPrefix(string(downloadtest.Binary(report, exitCode)), "#!/bin/sh\n")
	return []byte("#!/bin/sh\npwd > rehearsed\necho \"$@\" >> rehearsed\n" + body)
}

// snapshot returns the files and directories under dir with the contents of
// the files. It leaves out .update-lock, which an upgrade keeps.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		switch {
		case rel == "." || rel == lockName:
			return nil
		case d.IsDir():
			files[rel+"/"] = ""
		default:
			files[rel] = readFile(t, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return files
}

// assertSnapshot fails the test when the files under dir are not want.
func assertSnapshot(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	got := snapshot(t, dir)
	for name, content := range want {
		if gotContent, ok := got[name]; !ok {
			t.Errorf("%s is missing", name)
		} else if gotContent != content {
			t.Errorf("%s content = %q, want %q", name, gotContent, content)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s was created, want it not created", name)
		}
	}
}

// assertNoDownloadDir fails the test when dir has a .cli directory.
func assertNoDownloadDir(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, cliDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("os.Stat %s: err = %v, want fs.ErrNotExist", cliDir, err)
	}
}

func TestUpgradeWithRehearsesTheNewBinaryInTheProject(t *testing.T) {
	binary := recordingBinary(downloadtest.PassingReport, 0)
	srv := downloadtest.New(t, "v0.9.0", releaseWithBinary(binary))
	dir := rehearsalProject(t)

	upgraded, err := UpgradeWith(fakeClient(t, srv), dir, false)
	if err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}
	if !upgraded {
		t.Fatalf("upgraded = false, want true")
	}

	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, "rehearsed")), realDir+"\ncheck\n"; got != want {
		t.Fatalf("rehearsed = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), string(binary); got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	assertNoDownloadDir(t, dir)
}

func TestUpgradeWithStopsOnAFailedRehearsal(t *testing.T) {
	tests := []struct {
		name    string
		binary  []byte
		want    error
		wantMsg []string
	}{
		{
			name:    "failed migration",
			binary:  downloadtest.Binary(`{"version": "0.9.0", "passed": false, "failures": [{"kind": "migration", "migration": "v0.9.0/0-media-alt", "error": "no such column: alt"}]}`, 1),
			want:    ErrRehearsal,
			wantMsg: []string{"v0.9.0/0-media-alt", "no such column: alt"},
		},
		{
			name:    "failed migration with a theme failure and exit code 0",
			binary:  downloadtest.Binary(`{"version": "0.9.0", "passed": false, "failures": [{"kind": "theme", "theme": "folio", "rule": "theme-api"}, {"kind": "migration", "migration": "v0.9.0/1-slug", "error": "UNIQUE constraint failed"}]}`, 0),
			want:    ErrRehearsal,
			wantMsg: []string{"v0.9.0/1-slug", "UNIQUE constraint failed"},
		},
		{
			name:    "database older than v0.10",
			binary:  downloadtest.Binary(`{"version": "0.9.0", "passed": false, "failures": [{"kind": "database", "reason": "older_than_v0_10"}]}`, 1),
			want:    ErrDatabaseTooOld,
			wantMsg: []string{"v0.10", "https://docs.umono.dev/upgrading/before-v0-10/"},
		},
		{
			name:    "unknown failure kind",
			binary:  downloadtest.Binary(`{"version": "0.9.0", "passed": false, "failures": [{"kind": "disk", "detail": "no space left"}]}`, 1),
			want:    ErrRehearsal,
			wantMsg: []string{`{"kind":"disk","detail":"no space left"}`},
		},
		{
			name:    "no report",
			binary:  []byte("#!/bin/sh\necho 'opening the database' >&2\necho 'panic: runtime error: invalid memory address' >&2\nexit 2\n"),
			want:    ErrNoReport,
			wantMsg: []string{"panic: runtime error: invalid memory address", "exit status 2"},
		},
		{
			name:    "unreadable report",
			binary:  []byte("#!/bin/sh\necho 'migrations applied'\nexit 0\n"),
			want:    ErrNoReport,
			wantMsg: []string{"standard error is empty"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.New(t, "v0.9.0", releaseWithBinary(tc.binary))
			dir := rehearsalProject(t)
			before := snapshot(t, dir)

			upgraded, err := UpgradeWith(fakeClient(t, srv), dir, false)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want it to wrap %v", err, tc.want)
			}
			for _, msg := range tc.wantMsg {
				if !strings.Contains(err.Error(), msg) {
					t.Errorf("err = %v, want it to contain %q", err, msg)
				}
			}
			if upgraded {
				t.Fatalf("upgraded = true, want false")
			}
			assertSnapshot(t, dir, before)
		})
	}
}

func TestUpgradeWithPassesARehearsalWithOnlyThemeFailures(t *testing.T) {
	binary := downloadtest.Binary(`{"version": "0.9.0", "passed": false, "failures": [{"kind": "theme", "theme": "folio", "rule": "theme-api"}]}`, 1)
	srv := downloadtest.New(t, "v0.9.0", releaseWithBinary(binary))
	dir := rehearsalProject(t)

	if _, err := UpgradeWith(fakeClient(t, srv), dir, false); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), string(binary); got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	assertNoDownloadDir(t, dir)
}

func TestUpgradeWithRemovesAnEarlierDownloadDirectory(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
	dir := rehearsalProject(t)
	writeFiles(t, dir, map[string]string{
		".cli/update-download/umono":    "binary of an interrupted upgrade",
		".cli/update-download/leftover": "leftover",
	})

	if _, err := UpgradeWith(fakeClient(t, srv), dir, false); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	assertNoDownloadDir(t, dir)
}

func TestUpgradeWithStopsWhileTheUpdateIsLocked(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseWithBinary(recordingBinary(downloadtest.PassingReport, 0)))
	dir := rehearsalProject(t)

	// The lock is held through another open file, as the site's process
	// would hold it.
	lock, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open %s: %v", lockName, err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("flock: %v", err)
	}
	before := snapshot(t, dir)

	_, err = UpgradeWith(fakeClient(t, srv), dir, false)
	if !errors.Is(err, ErrUpdateLocked) {
		t.Fatalf("err = %v, want it to wrap ErrUpdateLocked", err)
	}
	if !strings.Contains(err.Error(), "automatic update") {
		t.Fatalf("err = %v, want it to contain %q", err, "automatic update")
	}
	assertSnapshot(t, dir, before)
}

func TestUpgradeWithStopsOnAPendingRestart(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseWithBinary(recordingBinary(downloadtest.PassingReport, 0)))
	dir := rehearsalProject(t)
	writeFiles(t, dir, map[string]string{
		pendingName: `{"version": "0.9.0"}`,
	})
	before := snapshot(t, dir)

	_, err := UpgradeWith(fakeClient(t, srv), dir, false)
	if !errors.Is(err, ErrRestartPending) {
		t.Fatalf("err = %v, want it to wrap ErrRestartPending", err)
	}
	if !strings.Contains(err.Error(), "restart") {
		t.Fatalf("err = %v, want it to contain %q", err, "restart")
	}
	for _, name := range []string{"checksums.txt", "umono.json", downloadtest.ArchiveName("v0.9.0")} {
		if srv.Requested(name) {
			t.Errorf("%s was requested, want it not requested", name)
		}
	}
	assertSnapshot(t, dir, before)
}

func TestUpgradeWithLooksForAPendingRestartAfterTheLock(t *testing.T) {
	dir := rehearsalProject(t)
	before := snapshot(t, dir)

	// The marker appears after the first look, while the archive is
	// downloaded, as an upgrade that another umono upgrade has just
	// applied would leave it.
	pending := `{"version": "0.9.0"}`
	archive := downloadtest.ArchiveName("v0.9.0")
	srv := downloadtest.NewWith(t, "v0.9.0", releaseWithBinary(recordingBinary(downloadtest.PassingReport, 0)), downloadtest.Options{
		OnRequest: func(name string) {
			if name != archive {
				return
			}
			if err := os.WriteFile(filepath.Join(dir, pendingName), []byte(pending), 0o644); err != nil {
				t.Errorf("write %s: %v", pendingName, err)
			}
		},
	})

	upgraded, err := UpgradeWith(fakeClient(t, srv), dir, false)
	if !errors.Is(err, ErrRestartPending) {
		t.Fatalf("err = %v, want it to wrap ErrRestartPending", err)
	}
	if upgraded {
		t.Fatalf("upgraded = true, want false")
	}
	if !srv.Requested(archive) {
		t.Fatalf("the archive was not requested, want the marker to appear after the first look")
	}

	want := map[string]string{pendingName: pending}
	for name, content := range before {
		want[name] = content
	}
	assertSnapshot(t, dir, want)
}
