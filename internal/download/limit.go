package download

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Every response read for a Umono release is limited. A response is read up
// to one byte past its limit, and if that byte arrives it is refused, not cut
// and used.
const (
	// MaxReleaseJSONSize is the maximum size of GitHub's JSON of a release.
	MaxReleaseJSONSize int64 = 1 << 20
	// MaxManifestSize is the maximum size of the umono.json manifest.
	MaxManifestSize int64 = 1 << 20
	// MaxChecksumsSize is the maximum size of checksums.txt.
	MaxChecksumsSize int64 = 64 << 10
	// MaxSignatureSize is the maximum size of checksums.txt.minisig.
	MaxSignatureSize int64 = 4 << 10
	// MaxArchiveSize is the maximum size of the archive of a platform.
	MaxArchiveSize int64 = 100 << 20
)

// ErrTooLarge is returned when a response is larger than its limit.
var ErrTooLarge = errors.New("larger than its limit")

// tooLarge returns the error for a response that is larger than its limit.
func tooLarge(name string, limit int64) error {
	return fmt.Errorf("%s is %w of %s", name, ErrTooLarge, formatSize(limit))
}

// formatSize returns n as a human readable size.
func formatSize(n int64) string {
	switch {
	case n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n/(1<<20))
	case n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n/(1<<10))
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// readLimited reads at most limit bytes from r. It returns an error if more
// than limit bytes are read.
func readLimited(r io.Reader, name string, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, tooLarge(name, limit)
	}

	return data, nil
}

// copyLimited copies at most limit bytes from r to w. It returns an error if
// more than limit bytes are copied.
func copyLimited(w io.Writer, r io.Reader, name string, limit int64) error {
	n, err := io.Copy(w, io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}

	if n > limit {
		return tooLarge(name, limit)
	}

	return nil
}

// limitedTransport reads every response body of the GitHub API whole, up to
// one byte past MaxReleaseJSONSize, so that bytes after the JSON value count
// too.
type limitedTransport struct{ base http.RoundTripper }

func (t limitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	data, err := readLimited(resp.Body, "the release information from GitHub", MaxReleaseJSONSize)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	resp.ContentLength = int64(len(data))
	return resp, nil
}
