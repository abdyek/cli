package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// releasePublicKey is the release key that install.sh embeds: the second
// line of umono-release.pub.
const releasePublicKey = "RWQGgUIoBpKgXX7FU6J2RYfPLy/XUVkGmiyh72idNzgDklCdteg1Wv8w"

// installTag is the tag of the fake latest release.
const installTag = "v0.6.0"

// fakeBinary is the umono in the archive of the fake release.
const fakeBinary = "#!/bin/sh\necho fake umono\n"

// fakeMinisign stands in for minisign in PATH, because the fake release
// cannot be signed with the real release key. It accepts only the arguments
// that install.sh passes and requires the release key. A signature is valid
// when its second line is "RU" and the SHA-256 of the file, which sign
// writes. Like minisign -Q, it prints only the trusted comment.
const fakeMinisign = `#!/bin/sh
verify=
prehashed=
quiet=
key=
file=
sig=
while [ $# -gt 0 ]; do
	case "$1" in
	-V) verify=1 ;;
	-H) prehashed=1 ;;
	-Q) quiet=1 ;;
	-P) key=$2; shift ;;
	-m) file=$2; shift ;;
	-x) sig=$2; shift ;;
	*) echo "fake minisign: unexpected argument $1" >&2; exit 2 ;;
	esac
	shift
done
if [ -z "$verify" ] || [ -z "$prehashed" ] || [ -z "$quiet" ]; then
	echo "fake minisign: -V, -H and -Q are required" >&2
	exit 2
fi
if [ "$key" != "` + releasePublicKey + `" ]; then
	echo "fake minisign: not the release key" >&2
	exit 1
fi
if [ ! -f "$sig" ]; then
	echo "fake minisign: no signature" >&2
	exit 1
fi
if command -v sha256sum > /dev/null 2>&1; then
	sum=$(sha256sum "$file" | cut -d ' ' -f 1)
else
	sum=$(shasum -a 256 "$file" | cut -d ' ' -f 1)
fi
if [ "$(sed -n 2p "$sig")" != "RU$sum" ]; then
	echo "Signature verification failed" >&2
	exit 1
fi
sed -n 3p "$sig" | sed 's/^trusted comment: //'
`

// fakeRelease is the latest release that the fake release server serves.
// A file that is nil is missing from the release.
type fakeRelease struct {
	archive   []byte
	checksums []byte
	signature []byte
}

func newFakeRelease(t *testing.T) *fakeRelease {
	t.Helper()
	r := &fakeRelease{archive: fakeArchive(t)}
	r.checksums = checksumsFor(sha256Hex(r.archive), installTag)
	r.signature = sign(r.checksums, "release cli@"+installTag)
	return r
}

// fakeArchive is an archive like the ones GoReleaser builds: umono, README.md
// and LICENSE at its root.
func fakeArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := []struct {
		name string
		mode int64
		body string
	}{
		{"umono", 0o755, fakeBinary},
		{"README.md", 0o644, "# Umono CLI\n"},
		{"LICENSE", 0o644, "MIT\n"},
	}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// checksumsFor is a checksums.txt that gives sum to the archives of all four
// platforms, so that the test does not depend on the platform it runs on.
func checksumsFor(sum, tag string) []byte {
	var b strings.Builder
	for _, platform := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"} {
		fmt.Fprintf(&b, "%s  umono-cli_%s_%s.tar.gz\n", sum, tag, platform)
	}
	return []byte(b.String())
}

// sign is a signature of checksums that fakeMinisign accepts.
func sign(checksums []byte, comment string) []byte {
	return []byte("untrusted comment: fake signature\nRU" + sha256Hex(checksums) + "\ntrusted comment: " + comment + "\nfake global signature\n")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// serve starts a fake release server with the paths of GitHub: the API's
// latest release and the downloads of github.com.
func (r *fakeRelease) serve(t *testing.T) string {
	t.Helper()
	files := map[string][]byte{
		"checksums.txt":         r.checksums,
		"checksums.txt.minisig": r.signature,
	}
	for _, platform := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"} {
		files["umono-cli_"+installTag+"_"+platform+".tar.gz"] = r.archive
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/umono-cms/cli/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"url":"https://api.github.com/repos/umono-cms/cli/releases/1","tag_name":%q,"name":%q,"draft":false}`, installTag, installTag)
	})
	mux.HandleFunc("GET /umono-cms/cli/releases/download/"+installTag+"/{name}", func(w http.ResponseWriter, req *http.Request) {
		body := files[req.PathValue("name")]
		if body == nil {
			http.NotFound(w, req)
			return
		}
		w.Write(body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// toolDir links the programs that install.sh and fakeMinisign run into a
// directory. PATH is only this directory, so a minisign installed on the
// machine is never found.
func toolDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tools := []string{"awk", "chmod", "curl", "cut", "gzip", "head", "mkdir", "mktemp", "mv", "rm", "sed", "sha256sum", "shasum", "tar", "uname", "wget"}
	for _, name := range tools {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runInstall runs install.sh with sh against the fake release server, as a
// user whose home is a new directory and without a terminal. With minisign,
// fakeMinisign is in PATH. It returns the output of the script, the path
// where the script installs umono and the error of the script.
func runInstall(t *testing.T, url string, minisign bool) (string, string, error) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	path := toolDir(t)
	if minisign {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "minisign"), []byte(fakeMinisign), 0o755); err != nil {
			t.Fatal(err)
		}
		path = bin + string(os.PathListSeparator) + path
	}
	home := t.TempDir()

	cmd := exec.Command(sh, "install.sh")
	cmd.Env = []string{
		"HOME=" + home,
		"PATH=" + path,
		"TMPDIR=" + t.TempDir(),
		"UMONO_INSTALL_BASE_URL=" + url,
	}
	out, err := cmd.CombinedOutput()
	return string(out), filepath.Join(home, ".local", "bin", "umono"), err
}

func skipUnsupportedPlatform(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("install.sh supports only Linux and macOS")
	}
}

func TestInstallScriptInstallsTheLatestRelease(t *testing.T) {
	skipUnsupportedPlatform(t)

	tests := []struct {
		name     string
		minisign bool
		change   func(r *fakeRelease)
		wantOut  []string
	}{
		{
			name:     "minisign verifies the signature",
			minisign: true,
			wantOut:  []string{"Checksum verified", "Signature verified: release cli@" + installTag},
		},
		{
			name:     "without minisign",
			minisign: false,
			wantOut: []string{
				"Checksum verified",
				"minisign is not installed, so the signature of the release was not verified",
				"minisign -V -H -P " + releasePublicKey + " -m checksums.txt -x checksums.txt.minisig",
				"Trusted comment: release cli@" + installTag,
				"https://docs.umono.dev/getting-started/installation/",
			},
		},
		{
			name:     "without minisign the signature is not needed",
			minisign: false,
			change:   func(r *fakeRelease) { r.signature = nil },
			wantOut:  []string{"Checksum verified", "minisign is not installed"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRelease(t)
			if tc.change != nil {
				tc.change(r)
			}
			out, binary, err := runInstall(t, r.serve(t), tc.minisign)
			if err != nil {
				t.Fatalf("install.sh: %v\n%s", err, out)
			}
			for _, want := range tc.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output does not contain %q:\n%s", want, out)
				}
			}
			if !tc.minisign && !strings.Contains(out, sha256Hex(r.archive)) {
				t.Errorf("output does not show the SHA-256 of the archive:\n%s", out)
			}
			if tc.minisign && strings.Contains(out, "not verified") {
				t.Errorf("output says that the signature was not verified:\n%s", out)
			}
			if strings.Contains(out, "\033[") {
				t.Errorf("output has colors without a terminal:\n%q", out)
			}

			got, err := os.ReadFile(binary)
			if err != nil {
				t.Fatalf("umono is not installed: %v\n%s", err, out)
			}
			if string(got) != fakeBinary {
				t.Errorf("installed umono = %q, want %q", got, fakeBinary)
			}
			info, err := os.Stat(binary)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o111 == 0 {
				t.Errorf("installed umono is not executable: %v", info.Mode())
			}
		})
	}
}

func TestInstallScriptRejectsTheRelease(t *testing.T) {
	skipUnsupportedPlatform(t)

	// Each change that breaks checksums.txt signs it again, so that only
	// the checksum fails.
	checksumCases := []struct {
		name    string
		change  func(r *fakeRelease)
		wantOut string
	}{
		{
			name:    "no checksums.txt",
			change:  func(r *fakeRelease) { r.checksums = nil },
			wantOut: "Failed to download checksums.txt of " + installTag,
		},
		{
			name: "no line for the archive",
			change: func(r *fakeRelease) {
				r.checksums = []byte(sha256Hex(r.archive) + "  umono-cli_" + installTag + "_freebsd_amd64.tar.gz\n")
				r.signature = sign(r.checksums, "release cli@"+installTag)
			},
			wantOut: "checksums.txt of " + installTag + " has no line for umono-cli_" + installTag + "_",
		},
		{
			name: "the line does not match",
			change: func(r *fakeRelease) {
				r.checksums = checksumsFor(sha256Hex([]byte("another archive")), installTag)
				r.signature = sign(r.checksums, "release cli@"+installTag)
			},
			wantOut: "does not match its checksum in checksums.txt of " + installTag,
		},
	}

	type rejectCase struct {
		name     string
		minisign bool
		change   func(r *fakeRelease)
		wantOut  string
	}
	var tests []rejectCase
	for _, c := range checksumCases {
		tests = append(tests,
			rejectCase{name: c.name + " with minisign", minisign: true, change: c.change, wantOut: c.wantOut},
			rejectCase{name: c.name + " without minisign", minisign: false, change: c.change, wantOut: c.wantOut},
		)
	}
	tests = append(tests,
		rejectCase{
			name:     "no signature",
			minisign: true,
			change:   func(r *fakeRelease) { r.signature = nil },
			wantOut:  "Failed to download checksums.txt.minisig of " + installTag,
		},
		rejectCase{
			name:     "the signature does not verify",
			minisign: true,
			change:   func(r *fakeRelease) { r.signature = sign([]byte("another checksums.txt"), "release cli@"+installTag) },
			wantOut:  "The signature of checksums.txt of " + installTag + " does not verify",
		},
		rejectCase{
			name:     "the signature names another tag",
			minisign: true,
			change:   func(r *fakeRelease) { r.signature = sign(r.checksums, "release cli@v0.5.9") },
			wantOut:  `The signature of checksums.txt names "release cli@v0.5.9", not "release cli@` + installTag + `"`,
		},
		rejectCase{
			name:     "the signature names a release of Umono",
			minisign: true,
			change:   func(r *fakeRelease) { r.signature = sign(r.checksums, "release umono@"+installTag) },
			wantOut:  `The signature of checksums.txt names "release umono@` + installTag + `"`,
		},
	)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRelease(t)
			tc.change(r)
			out, binary, err := runInstall(t, r.serve(t), tc.minisign)
			if err == nil {
				t.Fatalf("install.sh succeeded, want it to fail:\n%s", out)
			}
			if !strings.Contains(out, tc.wantOut) {
				t.Errorf("output does not contain %q:\n%s", tc.wantOut, out)
			}
			if _, err := os.Stat(binary); !os.IsNotExist(err) {
				t.Errorf("umono is installed, want nothing installed (stat: %v)", err)
			}
		})
	}
}
