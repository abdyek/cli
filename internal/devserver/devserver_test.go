package devserver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/cli/internal/download"
	"github.com/umono-cms/cli/internal/download/downloadtest"
	projectpkg "github.com/umono-cms/cli/internal/project"
	"github.com/umono-cms/cli/internal/umonoproject"
	"github.com/umono-cms/cli/internal/version"
	"github.com/umono-cms/themecore"
	"github.com/umono-cms/trust"
)

func releaseFiles(binary, min string) map[string][]byte {
	return map[string][]byte{
		"umono":        []byte(binary),
		".env.example": []byte("APP_ENV=\n"),
		"umono.json":   []byte(fmt.Sprintf(`{"min_cli_version": %q, "theme_api_current": %d, "theme_api_min": %d}`, min, themecore.ThemeAPICurrent(), themecore.ThemeAPIMin())),
	}
}

// fakeClient returns a client of a fake GitHub API that serves a valid
// release with files.
func fakeClient(t *testing.T, files map[string][]byte) *download.Client {
	t.Helper()
	return fakeClientWith(t, files, downloadtest.Options{})
}

// fakeClientWith returns a client of a fake GitHub API that serves a
// release with files, broken as opts says.
func fakeClientWith(t *testing.T, files map[string][]byte, opts downloadtest.Options) *download.Client {
	t.Helper()
	srv := downloadtest.NewWith(t, "v0.9.0", files, opts)
	verifier, err := trust.NewReleaseVerifier(srv.PublicKey)
	if err != nil {
		t.Fatalf("NewReleaseVerifier: %v", err)
	}
	client, err := download.NewClientWithURL(srv.URL, verifier)
	if err != nil {
		t.Fatalf("NewClientWithURL: %v", err)
	}
	return client
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func writeUmonoJSON(t *testing.T, project, s string) {
	t.Helper()
	dir := Dir(project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte(s), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}
}

func TestEnsureSetsTheServerUp(t *testing.T) {
	project := t.TempDir()
	created, err := Ensure(project, fakeClient(t, releaseFiles("binary", "0.0.0")))
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !created {
		t.Fatalf("created = false, want true")
	}

	if got, want := readFile(t, filepath.Join(Dir(project), "umono")), "binary"; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	env := readFile(t, filepath.Join(Dir(project), ".env"))
	if !strings.Contains(env, "HASHED_USERNAME=") {
		t.Fatalf(".env = %q, want it to contain %q", env, "HASHED_USERNAME=")
	}

	created, err = Ensure(project, nil)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if created {
		t.Fatalf("created = true, want false")
	}
}

func TestEnsureRefusesAnUnsignedRelease(t *testing.T) {
	project := t.TempDir()

	created, err := Ensure(project, fakeClientWith(t, releaseFiles("binary", "0.0.0"), downloadtest.Options{Unsigned: true}))
	if !errors.Is(err, download.ErrNoSignature) {
		t.Fatalf("err = %v, want errors.Is download.ErrNoSignature", err)
	}
	if created {
		t.Fatalf("created = true, want false")
	}

	if _, err := os.Stat(Dir(project)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("os.Stat(%s): err = %v, want fs.ErrNotExist", Dir(project), err)
	}
}

func TestEnsureLeavesNothingOnFailure(t *testing.T) {
	originalVersion := version.Version
	version.Version = "0.4.0"
	t.Cleanup(func() {
		version.Version = originalVersion
	})

	project := t.TempDir()
	if _, err := Ensure(project, fakeClient(t, releaseFiles("binary", "99.0.0"))); err == nil {
		t.Fatalf("Ensure returned nil error, want non-nil")
	}

	devDir := filepath.Join(project, ".dev")
	entries, err := os.ReadDir(devDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("os.ReadDir(%s): err = %v, want nil or fs.ErrNotExist", devDir, err)
		}
		return
	}
	if len(entries) != 0 {
		t.Fatalf("os.ReadDir(%s): %d entries, want 0", devDir, len(entries))
	}
}

func TestEnsureKeepsADirectoryThatIsNotAProject(t *testing.T) {
	project := t.TempDir()

	dbDir := Dir(project)
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dbDir, err)
	}
	dbPath := filepath.Join(dbDir, "umono.db")
	if err := os.WriteFile(dbPath, []byte("data"), 0o644); err != nil {
		t.Fatalf("write %s: %v", dbPath, err)
	}

	if _, err := Ensure(project, nil); err == nil {
		t.Fatalf("Ensure returned nil error, want non-nil")
	}

	if got, want := readFile(t, dbPath), "data"; got != want {
		t.Fatalf("umono.db content = %q, want %q", got, want)
	}
}

func TestCheckThemeAPI(t *testing.T) {
	cur, min := themecore.ThemeAPICurrent(), themecore.ThemeAPIMin()

	cases := []struct {
		name    string
		content string
	}{
		{
			"same range",
			fmt.Sprintf(`{"theme_api_current": %d, "theme_api_min": %d}`, cur, min),
		},
		{
			"runtime is newer",
			fmt.Sprintf(`{"theme_api_current": %d, "theme_api_min": %d}`, cur+1, min),
		},
		{
			"CLI is outdated",
			fmt.Sprintf(`{"theme_api_current": %d, "theme_api_min": %d}`, cur+1, cur+1),
		},
		{
			"no theme support",
			`{"min_cli_version": "0.0.0"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			writeUmonoJSON(t, project, tc.content)

			warning, err := CheckThemeAPI(project)

			switch tc.name {
			case "same range":
				if err != nil {
					t.Fatalf("CheckThemeAPI: err = %v, want nil", err)
				}
				if warning != "" {
					t.Fatalf("warning = %q, want empty", warning)
				}
			case "runtime is newer":
				if err != nil {
					t.Fatalf("CheckThemeAPI: err = %v, want nil", err)
				}
				if !strings.Contains(warning, "--update-server") {
					t.Fatalf("warning = %q, want it to contain %q", warning, "--update-server")
				}
			case "CLI is outdated":
				if !errors.Is(err, ErrCLIOutdated) {
					t.Fatalf("err = %v, want errors.Is ErrCLIOutdated", err)
				}
			case "no theme support":
				if !errors.Is(err, umonoproject.ErrNoThemeSupport) {
					t.Fatalf("err = %v, want errors.Is umonoproject.ErrNoThemeSupport", err)
				}
			}
		})
	}
}

func TestUpdateKeepsTheDatabase(t *testing.T) {
	newBinary := string(downloadtest.Binary(downloadtest.PassingReport, 0))

	project := t.TempDir()
	if _, err := Ensure(project, fakeClient(t, releaseFiles("old", "0.0.0"))); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	dbPath := filepath.Join(Dir(project), "umono.db")
	if err := os.WriteFile(dbPath, []byte("data"), 0o644); err != nil {
		t.Fatalf("write %s: %v", dbPath, err)
	}

	if err := Update(project, fakeClient(t, releaseFiles(newBinary, "0.0.0"))); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if got, want := readFile(t, filepath.Join(Dir(project), "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, dbPath), "data"; got != want {
		t.Fatalf("umono.db content = %q, want %q", got, want)
	}
}

func TestUpdateKeepsThePreviousServerAndWritesTheMarker(t *testing.T) {
	project := t.TempDir()
	if _, err := Ensure(project, fakeClient(t, releaseFiles("old", "0.0.0"))); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	manifestBefore := readFile(t, filepath.Join(Dir(project), "umono.json"))

	newBinary := string(downloadtest.Binary(downloadtest.PassingReport, 0))
	if err := Update(project, fakeClient(t, releaseFiles(newBinary, "0.0.0"))); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if got, want := readFile(t, filepath.Join(Dir(project), "umono")), newBinary; got != want {
		t.Errorf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(Dir(project), "umono.previous")), "old"; got != want {
		t.Errorf("umono.previous content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(Dir(project), "umono.json.previous")), manifestBefore; got != want {
		t.Errorf("umono.json.previous content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(Dir(project), ".update-pending")), `{"version":"0.9.0"}`; got != want {
		t.Errorf(".update-pending content = %q, want %q", got, want)
	}
}

func TestUpdateRefusesAnUnsignedRelease(t *testing.T) {
	project := t.TempDir()
	if _, err := Ensure(project, fakeClient(t, releaseFiles("old", "0.0.0"))); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	binaryPath := filepath.Join(Dir(project), "umono")
	manifestPath := filepath.Join(Dir(project), "umono.json")
	binaryBefore := readFile(t, binaryPath)
	manifestBefore := readFile(t, manifestPath)

	err := Update(project, fakeClientWith(t, releaseFiles("new", "0.0.0"), downloadtest.Options{Unsigned: true}))
	if !errors.Is(err, download.ErrNoSignature) {
		t.Fatalf("err = %v, want errors.Is download.ErrNoSignature", err)
	}

	if got := readFile(t, binaryPath); got != binaryBefore {
		t.Fatalf("umono content = %q, want %q", got, binaryBefore)
	}
	if got := readFile(t, manifestPath); got != manifestBefore {
		t.Fatalf("umono.json content = %q, want %q", got, manifestBefore)
	}
}

func TestUpdateStopsOnAFailedRehearsal(t *testing.T) {
	project := t.TempDir()
	if _, err := Ensure(project, fakeClient(t, releaseFiles("old", "0.0.0"))); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	binaryPath := filepath.Join(Dir(project), "umono")
	manifestPath := filepath.Join(Dir(project), "umono.json")
	binaryBefore := readFile(t, binaryPath)
	manifestBefore := readFile(t, manifestPath)

	report := `{"version": "0.9.0", "passed": false, "failures": [{"kind": "migration", "migration": "v0.9.0/0-media-alt", "error": "no such column: alt"}]}`
	err := Update(project, fakeClient(t, releaseFiles(string(downloadtest.Binary(report, 1)), "0.0.0")))
	if !errors.Is(err, projectpkg.ErrRehearsal) {
		t.Fatalf("err = %v, want errors.Is project.ErrRehearsal", err)
	}

	if got := readFile(t, binaryPath); got != binaryBefore {
		t.Fatalf("umono content = %q, want %q", got, binaryBefore)
	}
	if got := readFile(t, manifestPath); got != manifestBefore {
		t.Fatalf("umono.json content = %q, want %q", got, manifestBefore)
	}
	if _, err := os.Stat(filepath.Join(Dir(project), ".cli")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("os.Stat .cli: err = %v, want fs.ErrNotExist", err)
	}
}

func TestUpdateWithARelativeProjectDir(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := Ensure(".", fakeClient(t, releaseFiles("old", "0.0.0"))); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	newBinary := string(downloadtest.Binary(downloadtest.PassingReport, 0))
	if err := Update(".", fakeClient(t, releaseFiles(newBinary, "0.0.0"))); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if got, want := readFile(t, filepath.Join(Dir("."), "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(Dir("."), ".cli")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("os.Stat .cli: err = %v, want fs.ErrNotExist", err)
	}
}

func TestUpdateWithoutAServer(t *testing.T) {
	err := Update(t.TempDir(), fakeClient(t, releaseFiles("new", "0.0.0")))
	if !errors.Is(err, umonoproject.ErrNotUmonoProject) {
		t.Fatalf("err = %v, want errors.Is umonoproject.ErrNotUmonoProject", err)
	}
}
