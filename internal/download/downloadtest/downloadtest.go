// Package downloadtest serves a fake GitHub API with Umono releases, so the
// tests of the commands that download Umono do not go to GitHub. The releases
// are signed like real Umono releases: New generates a minisign key pair and
// signs checksums.txt with it, and Server.PublicKey holds the public key of
// that key pair.
package downloadtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/umono-cms/cli/internal/download"
	"golang.org/x/crypto/blake2b"
)

// Server is a fake GitHub API of umono-cms/umono with one release, which is
// also the latest. The release is signed like a real Umono release, with a
// minisign key that New generates.
type Server struct {
	*httptest.Server
	// Tag is the release's tag, for example "v0.9.0".
	Tag string
	// PublicKey is the second line of the minisign .pub file of the test
	// key that signs checksums.txt. A test verifies the release with
	// trust.NewReleaseVerifier(PublicKey).
	PublicKey string

	mu        sync.Mutex
	requested map[string]bool
}

// Options break one thing of the fake release. The zero value serves a
// valid release.
type Options struct {
	// Unsigned leaves checksums.txt.minisig out of the release.
	Unsigned bool
	// SignedRelease is the release the signature's trusted comment names,
	// like "umono@v0.8.0"; "umono@" + tag when empty.
	SignedRelease string
	// OtherKey signs checksums.txt with a key other than PublicKey's.
	OtherKey bool
	// NoChecksums leaves checksums.txt out of the release.
	NoChecksums bool
	// Unlisted names the files, the archive or umono.json, whose line
	// checksums.txt leaves out.
	Unlisted []string
	// Tampered names the files, the archive or umono.json, that are served
	// with one byte appended after checksums.txt is computed.
	Tampered []string
	// Oversized names the response served one byte larger than its limit
	// in package download: ReleaseJSON, checksums.txt,
	// checksums.txt.minisig, umono.json or the archive.
	Oversized string
	// OnRequest, when not nil, is called with the name of each file of the
	// release that the client requests, before the file is served. A test
	// changes the project with it while the release is downloaded.
	OnRequest func(name string)
}

// ReleaseJSON names GitHub's JSON of the release in Options.Oversized.
const ReleaseJSON = "release JSON"

// ArchiveName returns the name of the archive of this platform in the
// release tag, like "umono_0.9.0_Linux_x86_64.tar.gz".
func ArchiveName(tag string) string {
	osName, archName := platformNames()

	return "umono_" + strings.TrimPrefix(tag, "v") + "_" + osName + "_" + archName + ".tar.gz"
}

// New starts a fake GitHub API whose latest release tag has four assets:
// the archive of files for this platform (runtime.GOOS and runtime.GOARCH),
// checksums.txt with the SHA-256 of the archive and of umono.json,
// checksums.txt.minisig, the minisign signature of checksums.txt, and
// umono.json, the file of that name in files ("{}" without one). New
// generates the minisign key pair that signs checksums.txt; its public key is
// in Server.PublicKey. The server is closed at the end of the test.
func New(t testing.TB, tag string, files map[string][]byte) *Server {
	t.Helper()

	return NewWith(t, tag, files, Options{})
}

// NewWith starts a fake GitHub API like New does, with the release broken
// as opts says: the release has one thing wrong, so the test that uses it
// fails one check and no other.
func NewWith(t testing.TB, tag string, files map[string][]byte, opts Options) *Server {
	t.Helper()

	archiveName := ArchiveName(tag)

	archiveBytes, err := buildArchive(files)
	if err != nil {
		t.Fatalf("downloadtest: build archive: %v", err)
	}

	umonoJSON, ok := files["umono.json"]
	if !ok {
		umonoJSON = []byte("{}")
	}

	// The bytes of the files as they are served. An oversized file is padded
	// before its checksum is computed, so only its size is wrong.
	archiveOversized := opts.Oversized == archiveName

	servedArchive := archiveBytes
	if archiveOversized {
		// The oversized archive is streamed, so it is not in memory.
		servedArchive = nil
	}

	servedJSON := umonoJSON
	if opts.Oversized == "umono.json" {
		servedJSON = pad(servedJSON, download.MaxManifestSize+1, ' ')
	}

	archiveSum := sha256.Sum256(archiveBytes)
	if archiveOversized {
		archiveSum = zeroSum(download.MaxArchiveSize + 1)
	}
	jsonSum := sha256.Sum256(servedJSON)

	// checksums.txt has a line for the archive and one for umono.json,
	// unless they are unlisted.
	var checksums bytes.Buffer
	if !named(opts.Unlisted, archiveName) {
		fmt.Fprintf(&checksums, "%s  %s\n", hex.EncodeToString(archiveSum[:]), archiveName)
	}
	if !named(opts.Unlisted, "umono.json") {
		fmt.Fprintf(&checksums, "%s  umono.json\n", hex.EncodeToString(jsonSum[:]))
	}
	checksumsData := checksums.Bytes()

	// The signature is of the checksums.txt as it is served, without the
	// byte that tampering appends.
	signedChecksums := checksumsData
	if opts.Oversized == "checksums.txt" {
		signedChecksums = pad(signedChecksums, download.MaxChecksumsSize+1, '\n')
	}

	keyID, priv, publicKey, err := newKey()
	if err != nil {
		t.Fatalf("downloadtest: generate key: %v", err)
	}

	signKeyID, signKey := keyID, priv
	if opts.OtherKey {
		for {
			otherKeyID, otherKey, _, otherErr := newKey()
			if otherErr != nil {
				t.Fatalf("downloadtest: generate other key: %v", otherErr)
			}
			if otherKeyID == keyID {
				continue
			}
			signKeyID, signKey = otherKeyID, otherKey
			break
		}
	}

	signedRelease := opts.SignedRelease
	if signedRelease == "" {
		signedRelease = "umono@" + tag
	}

	signature := sign(signKeyID, signKey, signedChecksums, "release "+signedRelease)

	servedChecksums := signedChecksums
	if named(opts.Tampered, "checksums.txt") {
		servedChecksums = appendByte(servedChecksums)
	}

	servedSignature := signature
	if opts.Oversized == "checksums.txt.minisig" {
		servedSignature = pad(servedSignature, download.MaxSignatureSize+1, '\n')
	}
	if named(opts.Tampered, "checksums.txt.minisig") {
		servedSignature = appendByte(servedSignature)
	}

	if named(opts.Tampered, "umono.json") {
		servedJSON = appendByte(servedJSON)
	}

	if named(opts.Tampered, archiveName) && !archiveOversized {
		servedArchive = appendByte(servedArchive)
	}

	mux := http.NewServeMux()
	srv := &Server{
		Server:    httptest.NewServer(mux),
		Tag:       tag,
		PublicKey: base64.StdEncoding.EncodeToString(publicKey),
		requested: make(map[string]bool),
	}

	archiveSize := int64(len(servedArchive))
	if archiveOversized {
		archiveSize = download.MaxArchiveSize + 1
	}

	releaseBody, err := buildReleaseJSON(srv.URL, tag, archiveName, archiveSize, !opts.NoChecksums, !opts.Unsigned)
	if err != nil {
		t.Fatalf("downloadtest: build release JSON: %v", err)
	}

	if opts.Oversized == ReleaseJSON {
		releaseBody = pad(releaseBody, download.MaxReleaseJSONSize+1, ' ')
	}

	sendRelease := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(releaseBody)
	}
	mux.HandleFunc("/repos/umono-cms/umono/releases/latest", sendRelease)
	mux.HandleFunc("/repos/umono-cms/umono/releases/tags/"+tag, sendRelease)

	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/download/")
		srv.recordRequested(name)
		if opts.OnRequest != nil {
			opts.OnRequest(name)
		}

		switch name {
		case archiveName:
			if archiveOversized {
				_, _ = io.CopyN(w, zeroReader{}, download.MaxArchiveSize+1)
				return
			}
			_, _ = w.Write(servedArchive)
		case "checksums.txt":
			if opts.NoChecksums {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(servedChecksums)
		case "checksums.txt.minisig":
			if opts.Unsigned {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(servedSignature)
		case "umono.json":
			_, _ = w.Write(servedJSON)
		default:
			http.NotFound(w, r)
		}
	})

	t.Cleanup(func() {
		srv.Close()
	})

	return srv
}

// Requested reports whether the client requested the file name of the
// release, like "umono.json" or ArchiveName(tag).
func (s *Server) Requested(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.requested[name]
}

// recordRequested remembers that the client requested name.
func (s *Server) recordRequested(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.requested[name] = true
}

// newKey returns a new minisign key pair: its key id, its private key and
// the public key in the format of a .pub file.
func newKey() ([8]byte, ed25519.PrivateKey, []byte, error) {
	var keyID [8]byte
	if _, err := rand.Read(keyID[:]); err != nil {
		return keyID, nil, nil, err
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return keyID, nil, nil, err
	}

	publicKey := make([]byte, 0, 42)
	publicKey = append(publicKey, "Ed"...)
	publicKey = append(publicKey, keyID[:]...)
	publicKey = append(publicKey, pub...)

	return keyID, priv, publicKey, nil
}

// sign returns a minisign signature file of file with the trusted comment
// trusted: the Ed25519 signature of the BLAKE2b-512 hash of file ("ED").
func sign(keyID [8]byte, priv ed25519.PrivateKey, file []byte, trusted string) []byte {
	hash := blake2b.Sum512(file)
	sig := ed25519.Sign(priv, hash[:])
	raw := append(append([]byte("ED"), keyID[:]...), sig...)
	global := ed25519.Sign(priv, append(append([]byte{}, sig...), trusted...))
	return []byte("untrusted comment: downloadtest\n" +
		base64.StdEncoding.EncodeToString(raw) + "\n" +
		"trusted comment: " + trusted + "\n" +
		base64.StdEncoding.EncodeToString(global) + "\n")
}

// named reports whether name is in names.
func named(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}

	return false
}

// pad returns data padded with c to n bytes.
func pad(data []byte, n int64, c byte) []byte {
	if int64(len(data)) >= n {
		return data[:n]
	}

	padded := make([]byte, n)
	copy(padded, data)
	for i := int64(len(data)); i < n; i++ {
		padded[i] = c
	}

	return padded
}

// appendByte returns data with one byte appended.
func appendByte(data []byte) []byte {
	out := make([]byte, len(data)+1)
	copy(out, data)
	out[len(data)] = '\n'

	return out
}

// zeroSum returns the SHA-256 of n zero bytes.
func zeroSum(n int64) [32]byte {
	hash := sha256.New()
	_, _ = io.CopyN(hash, zeroReader{}, n)

	var sum [32]byte
	copy(sum[:], hash.Sum(nil))

	return sum
}

// zeroReader reads zero bytes.
type zeroReader struct{}

// Read fills p with zero bytes.
func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}

	return len(p), nil
}

func platformNames() (string, string) {
	osMap := map[string]string{
		"linux":  "Linux",
		"darwin": "Darwin",
	}
	archMap := map[string]string{
		"amd64": "x86_64",
		"arm64": "arm64",
	}

	osName, ok := osMap[runtime.GOOS]
	if !ok {
		osName = runtime.GOOS
	}

	archName, ok := archMap[runtime.GOARCH]
	if !ok {
		archName = runtime.GOARCH
	}

	return osName, archName
}

func buildArchive(files map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	for _, name := range names {
		mode := int64(0o644)
		if name == "umono" {
			mode = 0o755
		}
		hdr := &tar.Header{
			Name:     name,
			Mode:     mode,
			Size:     int64(len(files[name])),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(files[name]); err != nil {
			return nil, err
		}
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func buildReleaseJSON(serverURL, tag, archiveName string, archiveSize int64, withChecksums, withSignature bool) ([]byte, error) {
	type asset struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size,omitempty"`
	}
	type release struct {
		TagName string  `json:"tag_name"`
		Assets  []asset `json:"assets"`
	}

	assets := []asset{
		{Name: archiveName, BrowserDownloadURL: serverURL + "/download/" + archiveName, Size: archiveSize},
	}
	if withChecksums {
		assets = append(assets, asset{Name: "checksums.txt", BrowserDownloadURL: serverURL + "/download/checksums.txt"})
	}
	if withSignature {
		assets = append(assets, asset{Name: "checksums.txt.minisig", BrowserDownloadURL: serverURL + "/download/checksums.txt.minisig"})
	}
	assets = append(assets, asset{Name: "umono.json", BrowserDownloadURL: serverURL + "/download/umono.json"})

	return json.Marshal(release{
		TagName: tag,
		Assets:  assets,
	})
}

// Binary returns a fake Umono binary, a shell script, for the "umono" file
// of a release. Run with the argument check, it writes report to standard
// output and exits with exitCode, like the check mode of a real binary. Run
// with any other argument, it exits with 64.
func Binary(report string, exitCode int) []byte {
	return []byte(fmt.Sprintf(`#!/bin/sh
[ "$1" = check ] || exit 64
cat <<'REPORT'
%s
REPORT
exit %d
`, report, exitCode))
}

// PassingReport is the report of a check that passed.
const PassingReport = `{"version": "0.9.0", "passed": true, "failures": []}`
