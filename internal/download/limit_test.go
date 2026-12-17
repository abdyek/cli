package download

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestReadLimited(t *testing.T) {
	t.Run("exactly at the limit", func(t *testing.T) {
		content := bytes.Repeat([]byte("a"), int(MaxChecksumsSize))

		data, err := readLimited(bytes.NewReader(content), "checksums.txt", MaxChecksumsSize)
		if err != nil {
			t.Fatalf("readLimited() unexpected error: %v", err)
		}

		if int64(len(data)) != MaxChecksumsSize {
			t.Errorf("readLimited() read %d bytes, want %d", len(data), MaxChecksumsSize)
		}
	})

	t.Run("one byte past the limit", func(t *testing.T) {
		content := bytes.Repeat([]byte("a"), int(MaxChecksumsSize)+1)

		_, err := readLimited(bytes.NewReader(content), "checksums.txt", MaxChecksumsSize)
		if err == nil {
			t.Fatal("readLimited() expected error for oversized content")
		}

		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("readLimited() error = %v, want ErrTooLarge", err)
		}

		const want = "checksums.txt is larger than its limit of 64 KiB"
		if err.Error() != want {
			t.Errorf("readLimited() error = %q, want %q", err.Error(), want)
		}
	})
}

func TestCopyLimited(t *testing.T) {
	t.Run("exactly at the limit", func(t *testing.T) {
		content := bytes.Repeat([]byte("a"), int(MaxChecksumsSize))

		var buf bytes.Buffer
		if err := copyLimited(&buf, bytes.NewReader(content), "checksums.txt", MaxChecksumsSize); err != nil {
			t.Fatalf("copyLimited() unexpected error: %v", err)
		}

		if int64(buf.Len()) != MaxChecksumsSize {
			t.Errorf("copyLimited() copied %d bytes, want %d", buf.Len(), MaxChecksumsSize)
		}
	})

	t.Run("one byte past the limit", func(t *testing.T) {
		content := bytes.Repeat([]byte("a"), int(MaxChecksumsSize)+1)

		var buf bytes.Buffer
		err := copyLimited(&buf, bytes.NewReader(content), "checksums.txt", MaxChecksumsSize)
		if err == nil {
			t.Fatal("copyLimited() expected error for oversized content")
		}

		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("copyLimited() error = %v, want ErrTooLarge", err)
		}

		const want = "checksums.txt is larger than its limit of 64 KiB"
		if err.Error() != want {
			t.Errorf("copyLimited() error = %q, want %q", err.Error(), want)
		}
	})
}

func TestFormatSize(t *testing.T) {
	tests := []struct {
		size int64
		want string
	}{
		{size: 1 << 20, want: "1 MiB"},
		{size: 4 << 10, want: "4 KiB"},
		{size: 10, want: "10 bytes"},
	}

	for _, tt := range tests {
		if got := formatSize(tt.size); got != tt.want {
			t.Errorf("formatSize(%d) = %q, want %q", tt.size, got, tt.want)
		}
	}
}

func TestLimitedTransport(t *testing.T) {
	t.Run("exactly at the limit", func(t *testing.T) {
		body := paddedJSON(int(MaxReleaseJSONSize))
		srv := newJSONServer(body)
		defer srv.Close()

		client := &http.Client{Transport: limitedTransport{base: http.DefaultTransport}}

		resp, err := client.Get(srv.URL)
		if err != nil {
			t.Fatalf("Get() unexpected error: %v", err)
		}
		defer resp.Body.Close()

		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("ReadAll() unexpected error: %v", err)
		}

		if !bytes.Equal(data, body) {
			t.Errorf("ReadAll() read %d bytes, want %d", len(data), len(body))
		}
	})

	t.Run("one byte past the limit", func(t *testing.T) {
		body := paddedJSON(int(MaxReleaseJSONSize) + 1)
		srv := newJSONServer(body)
		defer srv.Close()

		client := &http.Client{Transport: limitedTransport{base: http.DefaultTransport}}

		_, err := client.Get(srv.URL)
		if err == nil {
			t.Fatal("Get() expected error for oversized response")
		}

		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("Get() error = %v, want ErrTooLarge", err)
		}

		const want = "the release information from GitHub is larger than its limit of 1 MiB"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Get() error = %q, want it to contain %q", err.Error(), want)
		}
	})
}

// newJSONServer returns a server that serves body.
func newJSONServer(body []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
}

// paddedJSON returns a JSON value of n bytes in total: the value followed by
// spaces, which a JSON decoder stops before.
func paddedJSON(n int) []byte {
	value := []byte(`{"tag_name": "v1.0.0"}`)
	if n <= len(value) {
		return value[:n]
	}

	body := make([]byte, 0, n)
	body = append(body, value...)
	for len(body) < n {
		body = append(body, ' ')
	}

	return body
}
