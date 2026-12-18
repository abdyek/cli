package project

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/cli/internal/download"
	"github.com/umono-cms/cli/internal/download/downloadtest"
)

// unsignedNotice is a part of what umono create says when it installs a
// release without a signature.
const unsignedNotice = "installed without a signature"

// oldRelease are the options of a fake release like a real release older
// than v0.11.0: it has no signature, and its checksums.txt has no line for
// umono.json.
var oldRelease = downloadtest.Options{Unsigned: true, Unlisted: []string{"umono.json"}}

// newProject returns a Project in a new directory that installs version.
func newProject(t *testing.T, version string) Project {
	t.Helper()
	return Project{Username: "admin", Password: "admin", Path: t.TempDir(), Port: "8999", Version: version}
}

// assertEmpty fails the test when dir is not empty.
func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("the project directory holds %d files, want none", len(entries))
	}
}

func TestCreateWithVersionInstallsAnUnsignedOldRelease(t *testing.T) {
	srv := downloadtest.NewWith(t, "v0.10.3", releaseFiles("0.0.0"), oldRelease)
	project := newProject(t, "v0.10.3")

	var out bytes.Buffer
	if err := createWith(fakeClient(t, srv), project, &out); err != nil {
		t.Fatalf("createWith: %v", err)
	}

	if got, want := readFile(t, filepath.Join(project.Path, "umono")), newBinary; got != want {
		t.Errorf("umono content = %q, want %q", got, want)
	}
	if env := readFile(t, filepath.Join(project.Path, ".env")); !strings.Contains(env, "PORT=8999") {
		t.Errorf(".env = %q, want it to contain %q", env, "PORT=8999")
	}
	if !strings.Contains(out.String(), unsignedNotice) || !strings.Contains(out.String(), "v0.10.3") {
		t.Errorf("output = %q, want it to say that v0.10.3 is %s", out.String(), unsignedNotice)
	}
	if srv.Requested("checksums.txt.minisig") {
		t.Errorf("checksums.txt.minisig was requested, want it not requested")
	}
}

func TestCreateWithoutVersionRefusesAnUnsignedOldRelease(t *testing.T) {
	srv := downloadtest.NewWith(t, "v0.10.3", releaseFiles("0.0.0"), oldRelease)
	project := newProject(t, "")

	var out bytes.Buffer
	err := createWith(fakeClient(t, srv), project, &out)
	if !errors.Is(err, download.ErrNoSignature) {
		t.Fatalf("err = %v, want it to wrap download.ErrNoSignature", err)
	}
	assertEmpty(t, project.Path)
	if srv.Requested(downloadtest.ArchiveName("v0.10.3")) {
		t.Errorf("the archive was requested, want it not requested")
	}
	if strings.Contains(out.String(), unsignedNotice) {
		t.Errorf("output = %q, want it not to contain %q", out.String(), unsignedNotice)
	}
}

func TestCreateWithVersionRefusesABadSignature(t *testing.T) {
	srv := downloadtest.NewWith(t, "v0.11.0", releaseFiles("0.0.0"), downloadtest.Options{OtherKey: true})
	project := newProject(t, "v0.11.0")

	var out bytes.Buffer
	err := createWith(fakeClient(t, srv), project, &out)
	if !errors.Is(err, download.ErrSignature) {
		t.Fatalf("err = %v, want it to wrap download.ErrSignature", err)
	}
	assertEmpty(t, project.Path)
	if srv.Requested(downloadtest.ArchiveName("v0.11.0")) {
		t.Errorf("the archive was requested, want it not requested")
	}
	if strings.Contains(out.String(), unsignedNotice) {
		t.Errorf("output = %q, want it not to contain %q", out.String(), unsignedNotice)
	}
}

func TestCreateWithVersionVerifiesASignedRelease(t *testing.T) {
	srv := downloadtest.New(t, "v0.11.0", releaseFiles("0.0.0"))
	project := newProject(t, "0.11.0")

	var out bytes.Buffer
	if err := createWith(fakeClient(t, srv), project, &out); err != nil {
		t.Fatalf("createWith: %v", err)
	}

	if got, want := readFile(t, filepath.Join(project.Path, "umono")), newBinary; got != want {
		t.Errorf("umono content = %q, want %q", got, want)
	}
	if !srv.Requested("checksums.txt.minisig") {
		t.Errorf("checksums.txt.minisig was not requested, want it requested")
	}
	if strings.Contains(out.String(), unsignedNotice) {
		t.Errorf("output = %q, want it not to contain %q", out.String(), unsignedNotice)
	}
}

func TestCreateWithVersionVerifiesTheArchiveOfAnOldRelease(t *testing.T) {
	archive := downloadtest.ArchiveName("v0.10.3")
	tests := []struct {
		name string
		opts downloadtest.Options
		want error
	}{
		{
			name: "archive does not match",
			opts: downloadtest.Options{Unsigned: true, Unlisted: []string{"umono.json"}, Tampered: []string{archive}},
			want: download.ErrChecksumMismatch,
		},
		{
			name: "archive not in checksums.txt",
			// checksums.txt keeps the line of umono.json: without any line
			// it would not parse.
			opts: downloadtest.Options{Unsigned: true, Unlisted: []string{archive}},
			want: download.ErrNotInChecksums,
		},
		{
			name: "no checksums.txt",
			opts: downloadtest.Options{Unsigned: true, NoChecksums: true},
			want: download.ErrNoChecksums,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.NewWith(t, "v0.10.3", releaseFiles("0.0.0"), tc.opts)
			project := newProject(t, "v0.10.3")

			var out bytes.Buffer
			err := createWith(fakeClient(t, srv), project, &out)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want it to wrap %v", err, tc.want)
			}
			assertEmpty(t, project.Path)
		})
	}
}

func TestCreateWithVersionRefusesAVersionThatIsNotAVersion(t *testing.T) {
	for _, version := range []string{"abc", "v0.10", "latest", "vv0.10.3"} {
		t.Run(version, func(t *testing.T) {
			srv := downloadtest.NewWith(t, "v0.10.3", releaseFiles("0.0.0"), oldRelease)
			project := newProject(t, version)

			var out bytes.Buffer
			err := createWith(fakeClient(t, srv), project, &out)
			if err == nil {
				t.Fatalf("createWith returned nil error, want non-nil")
			}
			if !strings.Contains(err.Error(), "is not a version") {
				t.Fatalf("err = %v, want it to contain %q", err, "is not a version")
			}
			assertEmpty(t, project.Path)
			for _, name := range []string{"checksums.txt", "umono.json", downloadtest.ArchiveName("v0.10.3")} {
				if srv.Requested(name) {
					t.Errorf("%s was requested, want it not requested", name)
				}
			}
		})
	}
}

func TestCreateWithVersionOfAMissingRelease(t *testing.T) {
	srv := downloadtest.NewWith(t, "v0.10.3", releaseFiles("0.0.0"), oldRelease)
	project := newProject(t, "v0.10.4")

	var out bytes.Buffer
	err := createWith(fakeClient(t, srv), project, &out)
	if err == nil {
		t.Fatalf("createWith returned nil error, want non-nil")
	}
	if !strings.Contains(err.Error(), "v0.10.4") {
		t.Fatalf("err = %v, want it to contain %q", err, "v0.10.4")
	}
	assertEmpty(t, project.Path)
}

func TestReleaseTag(t *testing.T) {
	tests := []struct {
		version string
		want    string
	}{
		{version: "v0.10.3", want: "v0.10.3"},
		{version: "0.10.3", want: "v0.10.3"},
		{version: "v1.0.0", want: "v1.0.0"},
	}
	for _, tc := range tests {
		got, err := ReleaseTag(tc.version)
		if err != nil {
			t.Fatalf("ReleaseTag(%q) err = %v, want nil", tc.version, err)
		}
		if got != tc.want {
			t.Fatalf("ReleaseTag(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestUnsignedRelease(t *testing.T) {
	tests := map[string]bool{
		"v0.5.0":   true,
		"v0.9.9":   true,
		"v0.10.3":  true,
		"v0.11.0":  false,
		"v0.11.1":  false,
		"v0.100.0": false,
		"v1.0.0":   false,
	}
	for tag, want := range tests {
		if got := unsignedRelease(tag); got != want {
			t.Errorf("unsignedRelease(%q) = %v, want %v", tag, got, want)
		}
	}
}

func TestCreateTellsAboutTheUpdateCheck(t *testing.T) {
	tests := []struct {
		name       string
		tag        string
		opts       downloadtest.Options
		version    string
		wantNotice bool
	}{
		{
			name:       "latest v0.11.0",
			tag:        "v0.11.0",
			wantNotice: true,
		},
		{
			name:       "--version v0.11.0",
			tag:        "v0.11.0",
			version:    "v0.11.0",
			wantNotice: true,
		},
		{
			name:       "--version v0.10.3",
			tag:        "v0.10.3",
			opts:       oldRelease,
			version:    "v0.10.3",
			wantNotice: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := downloadtest.NewWith(t, tc.tag, releaseFiles("0.0.0"), tc.opts)
			project := newProject(t, tc.version)

			var out bytes.Buffer
			tag, err := install(fakeClient(t, srv), project, &out)
			if err != nil {
				t.Fatalf("install: %v", err)
			}
			if tag != tc.tag {
				t.Fatalf("tag = %q, want %q", tag, tc.tag)
			}

			notice := UpdateCheckNotice(tag)
			if got := notice != ""; got != tc.wantNotice {
				t.Fatalf("UpdateCheckNotice(%q) = %q, want a notice: %v", tag, notice, tc.wantNotice)
			}
			if tc.wantNotice {
				for _, want := range []string{"GitHub", "admin panel", "https://docs.umono.dev/getting-started/automatic-updates/"} {
					if !strings.Contains(notice, want) {
						t.Errorf("UpdateCheckNotice(%q) = %q, want it to contain %q", tag, notice, want)
					}
				}
			}
		})
	}
}

func TestUpdateCheckNotice(t *testing.T) {
	tests := map[string]bool{
		"v0.9.0":     false,
		"v0.10.9":    false,
		"v0.11.0":    true,
		"v0.12.3":    true,
		"v1.0.0":     true,
		"v1.0.0-rc1": true,
	}
	for tag, want := range tests {
		if got := UpdateCheckNotice(tag) != ""; got != want {
			t.Errorf("UpdateCheckNotice(%q) gives a notice: %v, want %v", tag, got, want)
		}
	}
}
