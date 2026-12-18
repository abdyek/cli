package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/umono-cms/cli/internal/download"
	"github.com/umono-cms/cli/internal/download/downloadtest"
	"github.com/umono-cms/cli/internal/umonoproject"
	"github.com/umono-cms/cli/internal/version"
	"github.com/umono-cms/trust"
)

const builtTemplate = `schema = 'https://umono.dev/schemas/theme-built/v1'
id = '%s'
contract = 'example/blog@v1.0'
theme-api-version = %d
name = 'Test'
version = '%s'
built-at = 2026-10-14T00:00:00Z
`

// builtTOML returns a valid built.toml of the theme id at version with the
// Theme API version api.
func builtTOML(id, version string, api int) string {
	return fmt.Sprintf(builtTemplate, id, api, version)
}

func TestUpgradeRequiresAUmonoProject(t *testing.T) {
	dir := t.TempDir()

	binaryPath := filepath.Join(dir, "umono-linux-amd64")
	if err := os.WriteFile(binaryPath, []byte("binary"), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	_, err := Upgrade(dir, false)
	if !errors.Is(err, umonoproject.ErrNotUmonoProject) {
		t.Fatalf("err = %v, want ErrNotUmonoProject", err)
	}
}

func TestUpgradeLooksForTheBinaryAfterDetection(t *testing.T) {
	dir := t.TempDir()

	umonoJSONPath := filepath.Join(dir, "umono.json")
	if err := os.WriteFile(umonoJSONPath, []byte(`{"min_cli_version": "0.2.2"}`), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}

	_, err := Upgrade(dir, false)
	if err == nil {
		t.Fatalf("Upgrade returned nil error, want non-nil")
	}
	if errors.Is(err, umonoproject.ErrNotUmonoProject) {
		t.Fatalf("err = %v should not satisfy ErrNotUmonoProject", err)
	}
	if !strings.Contains(err.Error(), "binary") {
		t.Fatalf("err = %v, want it to contain %q", err, "binary")
	}
}

// writeFiles writes files, a map from a slash path to its content, under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o755); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
}

// readFile returns the content of path.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestApplyReleaseReplacesTheBinaryAndUmonoJSON(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeFiles(t, project, map[string]string{
		"umono":      "old binary",
		"umono.json": `{"min_cli_version": "0.2.2", "theme_api_current": 1, "theme_api_min": 1}`,
	})

	newManifest := `{"min_cli_version": "0.3.0", "theme_api_current": 2, "theme_api_min": 1}`
	writeFiles(t, release, map[string]string{
		"umono":      "new binary",
		"umono.json": newManifest,
	})

	if err := applyRelease(project, release, pendingMarker{Version: "0.3.0"}); err != nil {
		t.Fatalf("applyRelease returned err = %v, want nil", err)
	}

	if got, want := readFile(t, filepath.Join(project, "umono")), "new binary"; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(project, "umono.json")), newManifest; got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}
}

func TestApplyReleaseNeedsUmonoJSON(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeFiles(t, project, map[string]string{
		"umono":      "old binary",
		"umono.json": `{"min_cli_version": "0.2.2"}`,
	})

	writeFiles(t, release, map[string]string{
		"umono": "new binary",
	})

	err := applyRelease(project, release, pendingMarker{Version: "0.3.0"})
	if err == nil {
		t.Fatalf("applyRelease returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "umono.json") {
		t.Fatalf("err = %v, want it to contain %q", err, "umono.json")
	}

	if got, want := readFile(t, filepath.Join(project, "umono")), "old binary"; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(project, "umono.json")), `{"min_cli_version": "0.2.2"}`; got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}
}

func TestApplyReleaseNeedsTheBinary(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeFiles(t, project, map[string]string{
		"umono":      "old binary",
		"umono.json": `{"min_cli_version": "0.2.2"}`,
	})

	writeFiles(t, release, map[string]string{
		"umono.json": `{"min_cli_version": "0.3.0"}`,
	})

	err := applyRelease(project, release, pendingMarker{Version: "0.3.0"})
	if err == nil {
		t.Fatalf("applyRelease returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "binary") {
		t.Fatalf("err = %v, want it to contain %q", err, "binary")
	}

	if got, want := readFile(t, filepath.Join(project, "umono")), "old binary"; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(project, "umono.json")), `{"min_cli_version": "0.2.2"}`; got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}
}

// manifest returns the umono.json of content.
func manifest(t *testing.T, content string) umonoproject.Manifest {
	t.Helper()
	var m umonoproject.Manifest
	if err := json.Unmarshal([]byte(content), &m); err != nil {
		t.Fatalf("unmarshal umono.json: %v", err)
	}
	return m
}

func TestCheckInstalledThemesStopsOnAThemeOutsideTheRange(t *testing.T) {
	project := t.TempDir()

	writeFiles(t, project, map[string]string{
		"themes/acme/minimal/0.1.0/built.toml": builtTOML("acme/minimal", "0.1.0", 1),
	})

	m := manifest(t, `{"min_cli_version": "0.3.0", "theme_api_current": 2, "theme_api_min": 2}`)

	err := checkInstalledThemes(project, m, false, io.Discard)
	if err == nil {
		t.Fatalf("checkInstalledThemes returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "acme/minimal 0.1.0") {
		t.Fatalf("err = %v, want it to contain %q", err, "acme/minimal 0.1.0")
	}
	if !strings.Contains(err.Error(), "Theme API 1") {
		t.Fatalf("err = %v, want it to contain %q", err, "Theme API 1")
	}
	if !strings.Contains(err.Error(), "--allow-theme-break") {
		t.Fatalf("err = %v, want it to contain %q", err, "--allow-theme-break")
	}
}

func TestCheckInstalledThemesAllowsAThemeBreak(t *testing.T) {
	project := t.TempDir()

	writeFiles(t, project, map[string]string{
		"themes/acme/minimal/0.1.0/built.toml": builtTOML("acme/minimal", "0.1.0", 1),
	})

	m := manifest(t, `{"min_cli_version": "0.3.0", "theme_api_current": 2, "theme_api_min": 2}`)

	var out bytes.Buffer
	err := checkInstalledThemes(project, m, true, &out)
	if err != nil {
		t.Fatalf("checkInstalledThemes returned err = %v, want nil", err)
	}

	if !strings.Contains(out.String(), "acme/minimal 0.1.0") {
		t.Fatalf("out = %q, want it to contain %q", out.String(), "acme/minimal 0.1.0")
	}
}

func TestCheckInstalledThemesKeepsAThemeInTheRange(t *testing.T) {
	project := t.TempDir()

	writeFiles(t, project, map[string]string{
		"themes/acme/minimal/0.1.0/built.toml": builtTOML("acme/minimal", "0.1.0", 1),
	})

	m := manifest(t, `{"min_cli_version": "0.3.0", "theme_api_current": 2, "theme_api_min": 1}`)

	err := checkInstalledThemes(project, m, false, io.Discard)
	if err != nil {
		t.Fatalf("checkInstalledThemes returned err = %v, want nil", err)
	}
}

func TestCheckInstalledThemesStopsOnAnUnreadableTheme(t *testing.T) {
	project := t.TempDir()

	writeFiles(t, project, map[string]string{
		"themes/acme/broken/0.1.0/built.toml": "not a built.toml",
	})

	m := manifest(t, `{"min_cli_version": "0.3.0", "theme_api_current": 2, "theme_api_min": 1}`)

	err := checkInstalledThemes(project, m, false, io.Discard)
	if err == nil {
		t.Fatalf("checkInstalledThemes returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "acme/broken/0.1.0") {
		t.Fatalf("err = %v, want it to contain %q", err, "acme/broken/0.1.0")
	}
}

func TestCheckInstalledThemesSkipsTheDevTheme(t *testing.T) {
	project := t.TempDir()

	writeFiles(t, project, map[string]string{
		"themes/dev/dev/0.0.0/built.toml": "not a built.toml",
	})

	m := manifest(t, `{"min_cli_version": "0.3.0", "theme_api_current": 2, "theme_api_min": 1}`)

	err := checkInstalledThemes(project, m, false, io.Discard)
	if err != nil {
		t.Fatalf("checkInstalledThemes returned err = %v, want nil", err)
	}
}

func TestCheckInstalledThemesStopsWhenTheReleaseHasNoThemes(t *testing.T) {
	project := t.TempDir()

	writeFiles(t, project, map[string]string{
		"themes/acme/minimal/0.1.0/built.toml": builtTOML("acme/minimal", "0.1.0", 1),
	})

	m := manifest(t, `{"min_cli_version": "0.3.0"}`)

	err := checkInstalledThemes(project, m, false, io.Discard)
	if err == nil {
		t.Fatalf("checkInstalledThemes returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "acme/minimal 0.1.0") {
		t.Fatalf("err = %v, want it to contain %q", err, "acme/minimal 0.1.0")
	}
	if !strings.Contains(err.Error(), "does not support themes") {
		t.Fatalf("err = %v, want it to contain %q", err, "does not support themes")
	}
}

// newBinary is the binary of the fake releases. Its check mode passes.
var newBinary = string(downloadtest.Binary(downloadtest.PassingReport, 0))

// releaseFiles are the files of a fake Umono release with min_cli_version
// min.
func releaseFiles(min string) map[string][]byte {
	return map[string][]byte{
		"umono":        []byte(newBinary),
		"umono.json":   []byte(`{"min_cli_version": "` + min + `", "theme_api_current": 1, "theme_api_min": 1}`),
		".env.example": []byte("APP_ENV=\n"),
	}
}

// fakeClient returns a client of the fake GitHub API of srv that verifies
// releases with the key that signed them.
func fakeClient(t *testing.T, srv *downloadtest.Server) *download.Client {
	t.Helper()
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

// unverifiedArchiveName is the name of the archive of the v0.9.0 release in
// the fake releases of unverifiedReleases.
var unverifiedArchiveName = downloadtest.ArchiveName("v0.9.0")

// unverifiedReleases are fake releases of v0.9.0 that each fail one check:
// the signature, checksums.txt or the size of a response.
var unverifiedReleases = []struct {
	name         string
	opts         downloadtest.Options
	want         error    // errors.Is target
	wantMsg      string   // the error contains it; "" checks nothing
	notRequested []string // files of the release that must not be downloaded
}{
	{
		name:         "no signature",
		opts:         downloadtest.Options{Unsigned: true},
		want:         download.ErrNoSignature,
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "signature by another key",
		opts:         downloadtest.Options{OtherKey: true},
		want:         download.ErrSignature,
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "signature of another release",
		opts:         downloadtest.Options{SignedRelease: "umono@v0.8.0"},
		want:         download.ErrSignatureOtherRelease,
		wantMsg:      "umono@v0.8.0",
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "no checksums.txt",
		opts:         downloadtest.Options{NoChecksums: true},
		want:         download.ErrNoChecksums,
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "umono.json not in checksums.txt",
		opts:         downloadtest.Options{Unlisted: []string{"umono.json"}},
		want:         download.ErrNotInChecksums,
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "umono.json does not match",
		opts:         downloadtest.Options{Tampered: []string{"umono.json"}},
		want:         download.ErrChecksumMismatch,
		notRequested: []string{unverifiedArchiveName},
	},
	{
		name:         "archive not in checksums.txt",
		opts:         downloadtest.Options{Unlisted: []string{unverifiedArchiveName}},
		want:         download.ErrNotInChecksums,
		notRequested: []string{unverifiedArchiveName},
	},
	{
		name: "archive does not match",
		opts: downloadtest.Options{Tampered: []string{unverifiedArchiveName}},
		want: download.ErrChecksumMismatch,
	},
	{
		name:         "release JSON too large",
		opts:         downloadtest.Options{Oversized: downloadtest.ReleaseJSON},
		want:         download.ErrTooLarge,
		wantMsg:      "the release information from GitHub is larger than its limit of 1 MiB",
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "checksums.txt too large",
		opts:         downloadtest.Options{Oversized: "checksums.txt"},
		want:         download.ErrTooLarge,
		wantMsg:      "checksums.txt is larger than its limit of 64 KiB",
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "signature too large",
		opts:         downloadtest.Options{Oversized: "checksums.txt.minisig"},
		want:         download.ErrTooLarge,
		wantMsg:      "checksums.txt.minisig is larger than its limit of 4 KiB",
		notRequested: []string{unverifiedArchiveName, "umono.json"},
	},
	{
		name:         "umono.json too large",
		opts:         downloadtest.Options{Oversized: "umono.json"},
		want:         download.ErrTooLarge,
		wantMsg:      "umono.json is larger than its limit of 1 MiB",
		notRequested: []string{unverifiedArchiveName},
	},
	{
		name:    "archive too large",
		opts:    downloadtest.Options{Oversized: unverifiedArchiveName},
		want:    download.ErrTooLarge,
		wantMsg: unverifiedArchiveName + " is larger than its limit of 100 MiB",
	},
}

func TestCreateWithDownloadsTheLatestRelease(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
	client := fakeClient(t, srv)
	dir := t.TempDir()
	err := CreateWith(client, Project{Username: "admin", Password: "admin", Path: dir, Port: "8999"})
	if err != nil {
		t.Fatalf("CreateWith: %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	env := readFile(t, filepath.Join(dir, ".env"))
	if !strings.Contains(env, "HASHED_USERNAME=") {
		t.Fatalf(".env = %q, want it to contain %q", env, "HASHED_USERNAME=")
	}
	if !strings.Contains(env, "PORT=8999") {
		t.Fatalf(".env = %q, want it to contain %q", env, "PORT=8999")
	}
}

func TestCreateWithStopsOnAnOldCLI(t *testing.T) {
	originalVersion := version.Version
	version.Version = "0.4.0"
	t.Cleanup(func() {
		version.Version = originalVersion
	})

	srv := downloadtest.New(t, "v0.9.0", releaseFiles("99.0.0"))
	client := fakeClient(t, srv)
	dir := t.TempDir()
	err := CreateWith(client, Project{Username: "admin", Password: "admin", Path: dir, Port: "8999"})
	if err == nil {
		t.Fatalf("CreateWith returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "CLI version incompatible") {
		t.Fatalf("err = %v, want it to contain %q", err, "CLI version incompatible")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "umono")); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("os.Stat umono: err = %v, want fs.ErrNotExist", statErr)
	}
	if srv.Requested(downloadtest.ArchiveName("v0.9.0")) {
		t.Fatalf("the archive was requested, want it not requested")
	}
}

func TestUpgradeWithReplacesTheBinaryAndUmonoJSON(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
	client := fakeClient(t, srv)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "umono"), []byte("old binary"), 0o755); err != nil {
		t.Fatalf("write umono: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte(`{"min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}
	if _, err := UpgradeWith(client, dir, false); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono.json")), string(releaseFiles("0.0.0")["umono.json"]); got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}
}

// themeReleaseFiles are the files of a fake Umono release whose umono.json
// has the Theme API range apiMin to apiCurrent.
func themeReleaseFiles(apiMin, apiCurrent int) map[string][]byte {
	return map[string][]byte{
		"umono":        []byte(newBinary),
		"umono.json":   []byte(fmt.Sprintf(`{"min_cli_version": "0.0.0", "theme_api_current": %d, "theme_api_min": %d}`, apiCurrent, apiMin)),
		".env.example": []byte("APP_ENV=\n"),
	}
}

// writeThemeProject writes a project with an old binary, an umono.json whose
// Theme API range is 1 to 1, and the theme acme/minimal 0.1.0 of Theme API 1.
func writeThemeProject(t *testing.T, dir string) {
	t.Helper()
	writeFiles(t, dir, map[string]string{
		"umono":                                "old binary",
		"umono.json":                           `{"min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`,
		"themes/acme/minimal/0.1.0/built.toml": builtTOML("acme/minimal", "0.1.0", 1),
	})
}

func TestUpgradeWithStopsOnAThemeOutsideTheRangeBeforeTheDownload(t *testing.T) {
	srv := downloadtest.New(t, "v0.9.0", themeReleaseFiles(2, 2))
	client := fakeClient(t, srv)
	dir := t.TempDir()
	writeThemeProject(t, dir)

	_, err := UpgradeWith(client, dir, false)
	if err == nil {
		t.Fatalf("UpgradeWith returned nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "acme/minimal 0.1.0") {
		t.Fatalf("err = %v, want it to contain %q", err, "acme/minimal 0.1.0")
	}
	if !strings.Contains(err.Error(), "--allow-theme-break") {
		t.Fatalf("err = %v, want it to contain %q", err, "--allow-theme-break")
	}
	if srv.Requested(downloadtest.ArchiveName("v0.9.0")) {
		t.Fatalf("the archive was requested, want it not requested")
	}

	if got, want := readFile(t, filepath.Join(dir, "umono")), "old binary"; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono.json")), `{"min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`; got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}

	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatalf("ReadDir: %v", readErr)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	if want := []string{"themes", "umono", "umono.json"}; !slices.Equal(names, want) {
		t.Fatalf("the project directory holds %v, want %v", names, want)
	}
}

func TestUpgradeWithAllowsAThemeBreak(t *testing.T) {
	release := themeReleaseFiles(2, 2)
	srv := downloadtest.New(t, "v0.9.0", release)
	client := fakeClient(t, srv)
	dir := t.TempDir()
	writeThemeProject(t, dir)

	if _, err := UpgradeWith(client, dir, true); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}
	if !srv.Requested(downloadtest.ArchiveName("v0.9.0")) {
		t.Fatalf("the archive was not requested, want it requested")
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono.json")), string(release["umono.json"]); got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}
}

func TestUpgradeWithKeepsAThemeInTheRange(t *testing.T) {
	release := themeReleaseFiles(1, 2)
	srv := downloadtest.New(t, "v0.9.0", release)
	client := fakeClient(t, srv)
	dir := t.TempDir()
	writeThemeProject(t, dir)

	if _, err := UpgradeWith(client, dir, false); err != nil {
		t.Fatalf("UpgradeWith: %v", err)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
		t.Fatalf("umono content = %q, want %q", got, want)
	}
	if got, want := readFile(t, filepath.Join(dir, "umono.json")), string(release["umono.json"]); got != want {
		t.Fatalf("umono.json content = %q, want %q", got, want)
	}
}

// releaseFileNames are the files of the fake release of v0.9.0 that the
// client downloads.
var releaseFileNames = []string{"checksums.txt", "checksums.txt.minisig", "umono.json", downloadtest.ArchiveName("v0.9.0")}

func TestUpgradeWithComparesTheInstalledVersion(t *testing.T) {
	tests := []struct {
		name        string
		version     string // the JSON of the version field; "" for no field
		wantUpgrade bool
		wantErrs    []string
	}{
		{name: "same version", version: `"0.9.0"`, wantUpgrade: false},
		{name: "newer installed version", version: `"0.10.0"`, wantUpgrade: false},
		{name: "older installed version", version: `"0.8.0"`, wantUpgrade: true},
		{name: "no version", version: "", wantUpgrade: true},
		{name: "not a version", version: `"abc"`, wantErrs: []string{"abc", "version"}},
		{name: "version with a v", version: `"v0.11.0"`, wantErrs: []string{"v0.11.0", "version"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.New(t, "v0.9.0", releaseFiles("0.0.0"))
			client := fakeClient(t, srv)
			dir := t.TempDir()

			versionField := ""
			if tc.version != "" {
				versionField = `"version": ` + tc.version + `, `
			}
			projectManifest := fmt.Sprintf(`{"min_cli_version": "0.0.0", %s"theme_api_current": 1, "theme_api_min": 1}`, versionField)
			writeFiles(t, dir, map[string]string{
				"umono":      "old binary",
				"umono.json": projectManifest,
			})

			upgraded, err := UpgradeWith(client, dir, false)

			switch {
			case len(tc.wantErrs) > 0:
				if err == nil {
					t.Fatalf("UpgradeWith returned nil error, want non-nil")
				}
				for _, want := range tc.wantErrs {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("err = %v, want it to contain %q", err, want)
					}
				}
				if upgraded {
					t.Errorf("upgraded = true, want false")
				}
			case tc.wantUpgrade:
				if err != nil {
					t.Fatalf("UpgradeWith returned err = %v, want nil", err)
				}
				if !upgraded {
					t.Fatalf("upgraded = false, want true")
				}
				if !srv.Requested(downloadtest.ArchiveName("v0.9.0")) {
					t.Fatalf("the archive was not requested, want it requested")
				}
				if got, want := readFile(t, filepath.Join(dir, "umono")), newBinary; got != want {
					t.Fatalf("umono content = %q, want %q", got, want)
				}
			default:
				if err != nil {
					t.Fatalf("UpgradeWith returned err = %v, want nil", err)
				}
				if upgraded {
					t.Fatalf("upgraded = true, want false")
				}
			}

			if !tc.wantUpgrade {
				for _, name := range releaseFileNames {
					if srv.Requested(name) {
						t.Errorf("%s was requested, want it not requested", name)
					}
				}
				if got, want := readFile(t, filepath.Join(dir, "umono")), "old binary"; got != want {
					t.Fatalf("umono content = %q, want %q", got, want)
				}
				if got, want := readFile(t, filepath.Join(dir, "umono.json")), projectManifest; got != want {
					t.Fatalf("umono.json content = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestCreateWithRefusesAnUnverifiedRelease(t *testing.T) {
	for _, tc := range unverifiedReleases {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.NewWith(t, "v0.9.0", releaseFiles("0.0.0"), tc.opts)
			client := fakeClient(t, srv)
			dir := t.TempDir()

			err := CreateWith(client, Project{Username: "admin", Password: "admin", Path: dir, Port: "8999"})
			if err == nil {
				t.Fatalf("CreateWith returned nil, want non-nil")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want it to wrap %v", err, tc.want)
			}
			if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.wantMsg)
			}

			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatalf("ReadDir: %v", readErr)
			}
			if len(entries) != 0 {
				t.Fatalf("the project directory holds %d files, want none", len(entries))
			}

			for _, name := range tc.notRequested {
				if srv.Requested(name) {
					t.Errorf("%s was requested, want it not requested", name)
				}
			}
		})
	}
}

func TestUpgradeWithRefusesAnUnverifiedRelease(t *testing.T) {
	for _, tc := range unverifiedReleases {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.NewWith(t, "v0.9.0", releaseFiles("0.0.0"), tc.opts)
			client := fakeClient(t, srv)
			dir := t.TempDir()

			oldManifest := `{"min_cli_version": "0.0.0", "theme_api_current": 1, "theme_api_min": 1}`
			if err := os.WriteFile(filepath.Join(dir, "umono"), []byte("old binary"), 0o755); err != nil {
				t.Fatalf("write umono: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte(oldManifest), 0o644); err != nil {
				t.Fatalf("write umono.json: %v", err)
			}

			_, err := UpgradeWith(client, dir, false)
			if err == nil {
				t.Fatalf("UpgradeWith returned nil, want non-nil")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want it to wrap %v", err, tc.want)
			}
			if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.wantMsg)
			}

			if got, want := readFile(t, filepath.Join(dir, "umono")), "old binary"; got != want {
				t.Fatalf("umono content = %q, want %q", got, want)
			}
			if got, want := readFile(t, filepath.Join(dir, "umono.json")), oldManifest; got != want {
				t.Fatalf("umono.json content = %q, want %q", got, want)
			}

			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatalf("ReadDir: %v", readErr)
			}
			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if want := []string{"umono", "umono.json"}; !slices.Equal(names, want) {
				t.Fatalf("the project directory holds %v, want %v", names, want)
			}

			for _, name := range tc.notRequested {
				if srv.Requested(name) {
					t.Errorf("%s was requested, want it not requested", name)
				}
			}
		})
	}
}
