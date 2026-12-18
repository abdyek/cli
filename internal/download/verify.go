package download

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/umono-cms/cli/internal/checksum"
	"github.com/umono-cms/cli/internal/umonoproject"
)

// Manifest is the release's umono.json, which the CLI reads before it
// downloads the archive: its min_cli_version and its Theme API range.
type Manifest = umonoproject.Manifest

// The errors of a verification. A caller tells them apart with errors.Is.
var (
	// ErrNoChecksums is returned when a release has no checksums.txt.
	ErrNoChecksums = errors.New("the release has no checksums.txt")
	// ErrNoSignature is returned when a release has no checksums.txt.minisig.
	ErrNoSignature = errors.New("the release has no checksums.txt.minisig")
	// ErrSignature is returned when the signature of checksums.txt does not
	// verify.
	ErrSignature = errors.New("the signature of checksums.txt does not verify")
	// ErrSignatureOtherRelease is returned when the signature of
	// checksums.txt verifies for another release than the one it is
	// downloaded for.
	ErrSignatureOtherRelease = errors.New("the signature of checksums.txt names another release")
	// ErrNoManifest is returned when a release has no umono.json.
	ErrNoManifest = errors.New("the release has no umono.json")
	// ErrNotInChecksums is returned when a file has no line in checksums.txt.
	ErrNotInChecksums = errors.New("the file has no line in checksums.txt")
	// ErrChecksumMismatch is returned when a file does not match its line in
	// checksums.txt.
	ErrChecksumMismatch = errors.New("the file does not match its line in checksums.txt")
)

// VerifiedRelease is a release whose checksums.txt is verified with its
// signature and whose umono.json is verified with checksums.txt.
type VerifiedRelease struct {
	Tag       string
	Manifest  Manifest
	release   *Release
	checksums *checksum.Verifier
}

// fetch downloads url and returns its bytes. The name names the file in
// errors, and the limit is the maximum size of the file.
func (c *Client) fetch(url, name string, limit int64) ([]byte, error) {
	resp, err := c.http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("could not download %s: %w", name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("could not download %s: %s", name, resp.Status)
	}

	return readLimited(resp.Body, name, limit)
}

// Verify downloads checksums.txt and checksums.txt.minisig of rel and
// verifies the signature with the release key for "umono@" + rel.Tag. Only
// then it downloads umono.json and verifies it with checksums.txt. It
// downloads nothing else.
func (c *Client) Verify(rel *Release) (*VerifiedRelease, error) {
	sumsURL, ok := rel.assets["checksums.txt"]
	if !ok {
		return nil, fmt.Errorf("release %s: %w", rel.Tag, ErrNoChecksums)
	}

	sigURL, ok := rel.assets["checksums.txt.minisig"]
	if !ok {
		return nil, fmt.Errorf("release %s: %w", rel.Tag, ErrNoSignature)
	}

	fmt.Printf("🔐 Verifying the signature of release %s...\n", rel.Tag)

	sums, err := c.fetch(sumsURL, "checksums.txt", MaxChecksumsSize)
	if err != nil {
		return nil, err
	}

	sig, err := c.fetch(sigURL, "checksums.txt.minisig", MaxSignatureSize)
	if err != nil {
		return nil, err
	}

	if err := c.verifySignature(sums, sig, rel.Tag); err != nil {
		return nil, err
	}

	checksums := checksum.NewVerifier()
	if err := checksums.LoadFromBytes(sums); err != nil {
		return nil, fmt.Errorf("release %s: checksums.txt: %w", rel.Tag, err)
	}

	manifestURL, ok := rel.assets["umono.json"]
	if !ok {
		return nil, fmt.Errorf("release %s: %w", rel.Tag, ErrNoManifest)
	}

	if !checksums.HasChecksum("umono.json") {
		return nil, fmt.Errorf("release %s: umono.json: %w", rel.Tag, ErrNotInChecksums)
	}

	data, err := c.fetch(manifestURL, "umono.json", MaxManifestSize)
	if err != nil {
		return nil, err
	}

	if _, err := checksums.VerifyReader(bytes.NewReader(data), "umono.json"); err != nil {
		return nil, mismatch(rel.Tag, "umono.json", err)
	}

	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("release %s: failed to parse umono.json: %w", rel.Tag, err)
	}

	fmt.Printf("✅ Signature verified (release umono@%s)\n", rel.Tag)

	return &VerifiedRelease{
		Tag:       rel.Tag,
		Manifest:  manifest,
		release:   rel,
		checksums: checksums,
	}, nil
}

// verifySignature verifies sig against checksums for "umono@" + tag. A
// signature that verifies for another release it names is
// ErrSignatureOtherRelease; any other failure is ErrSignature.
func (c *Client) verifySignature(checksums, sig []byte, tag string) error {
	want := "umono@" + tag

	err := c.release.Verify(checksums, sig, want)
	if err == nil {
		return nil
	}

	if named := signedRelease(sig); named != "" && named != want && c.release.Verify(checksums, sig, named) == nil {
		return fmt.Errorf("release %s: %w: %s, not %s", tag, ErrSignatureOtherRelease, named, want)
	}

	return fmt.Errorf("release %s: %w: %w", tag, ErrSignature, err)
}

// signedRelease returns the release that the trusted comment of sig names,
// like "umono@v0.11.0", or "" when its third line is not
// "trusted comment: release <name>".
func signedRelease(sig []byte) string {
	lines := strings.Split(string(sig), "\n")
	if len(lines) < 3 {
		return ""
	}

	name, ok := strings.CutPrefix(strings.TrimSuffix(lines[2], "\r"), "trusted comment: release ")
	if !ok {
		return ""
	}

	return name
}

// mismatch returns the error of a file whose SHA-256 is not the one in
// checksums.txt.
func mismatch(tag, name string, err error) error {
	var e *checksum.ChecksumMismatchError
	if errors.As(err, &e) {
		return fmt.Errorf("release %s: %w: %s: expected %s, got %s; the file may be corrupted or tampered with", tag, ErrChecksumMismatch, name, e.Expected, e.Actual)
	}

	return fmt.Errorf("release %s: %s: %w", tag, name, err)
}

// DownloadAndExtract downloads the archive of vr for this platform into
// destDir, verifies it with checksums.txt, extracts it to destDir and
// removes the archive. It creates destDir when it does not exist.
func (c *Client) DownloadAndExtract(vr *VerifiedRelease, destDir string) error {
	name, err := vr.release.archiveName()
	if err != nil {
		return err
	}

	url := vr.release.assets[name]

	if !vr.checksums.HasChecksum(name) {
		return fmt.Errorf("release %s: %s: %w", vr.Tag, name, ErrNotInChecksums)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(destDir, ".umono-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmpFile.Name())
	defer tmpFile.Close()

	fmt.Printf("📦 Downloading %s (%s)...\n", name, vr.Tag)

	resp, err := c.http.Get(url)
	if err != nil {
		return fmt.Errorf("could not download %s: %w", name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("could not download %s: %s", name, resp.Status)
	}

	if err := copyLimited(tmpFile, resp.Body, name, MaxArchiveSize); err != nil {
		return err
	}

	fmt.Printf("🔍 Verifying %s...\n", name)

	if err := vr.checksums.VerifyFile(tmpFile.Name(), name); err != nil {
		return mismatch(vr.Tag, name, err)
	}

	fmt.Println("✅ Checksum verified")

	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		return err
	}

	fmt.Printf("📂 Extracting to %s...\n", destDir)

	if err := extractTarGz(tmpFile, destDir); err != nil {
		return err
	}

	fmt.Println("✅ Download completed successfully!")

	return nil
}

// VerifyUnsigned downloads checksums.txt and umono.json of rel without
// looking for a signature. It is only for a release older than v0.11.0, the
// first signed release, that umono create --version names explicitly: those
// releases have no signature, and their checksums.txt has no line for
// umono.json, so umono.json is not verified either. The archive is still
// verified with checksums.txt by DownloadAndExtract, and a release without
// checksums.txt is ErrNoChecksums.
func (c *Client) VerifyUnsigned(rel *Release) (*VerifiedRelease, error) {
	sumsURL, ok := rel.assets["checksums.txt"]
	if !ok {
		return nil, fmt.Errorf("release %s: %w", rel.Tag, ErrNoChecksums)
	}

	sums, err := c.fetch(sumsURL, "checksums.txt", MaxChecksumsSize)
	if err != nil {
		return nil, err
	}

	checksums := checksum.NewVerifier()
	if err := checksums.LoadFromBytes(sums); err != nil {
		return nil, fmt.Errorf("release %s: checksums.txt: %w", rel.Tag, err)
	}

	manifestURL, ok := rel.assets["umono.json"]
	if !ok {
		return nil, fmt.Errorf("release %s: %w", rel.Tag, ErrNoManifest)
	}

	data, err := c.fetch(manifestURL, "umono.json", MaxManifestSize)
	if err != nil {
		return nil, err
	}

	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("release %s: failed to parse umono.json: %w", rel.Tag, err)
	}

	return &VerifiedRelease{
		Tag:       rel.Tag,
		Manifest:  manifest,
		release:   rel,
		checksums: checksums,
	}, nil
}
