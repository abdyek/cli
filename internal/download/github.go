package download

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/google/go-github/v68/github"
	"github.com/umono-cms/trust"
)

const (
	owner = "umono-cms"
	repo  = "umono"
)

type Client struct {
	gh      *github.Client
	release *trust.ReleaseVerifier
	http    *http.Client
}

func NewClient() *Client {
	return &Client{
		gh:      newGitHubClient(),
		release: trust.Release(),
		http:    http.DefaultClient,
	}
}

// NewClientWithURL returns a client of the GitHub API at apiURL instead of
// api.github.com that verifies release signatures with release, for example a
// fake API and a test key in tests; production code uses NewClient.
func NewClientWithURL(apiURL string, release *trust.ReleaseVerifier) (*Client, error) {
	u, err := url.Parse(strings.TrimSuffix(apiURL, "/") + "/")
	if err != nil {
		return nil, err
	}
	gh := newGitHubClient()
	gh.BaseURL = u
	return &Client{gh: gh, release: release, http: http.DefaultClient}, nil
}

// newGitHubClient returns a client of the GitHub API whose responses are
// limited in size.
func newGitHubClient() *github.Client {
	return github.NewClient(&http.Client{Transport: limitedTransport{base: http.DefaultTransport}})
}

// Release is a Umono release as GitHub's JSON lists it: its tag and the
// download URLs of its files. Nothing of it is verified yet.
type Release struct {
	Tag    string
	assets map[string]string // file name -> browser_download_url
}

// LatestRelease returns the latest release of umono-cms/umono; nothing of it
// is verified yet.
func (c *Client) LatestRelease() (*Release, error) {
	ctx := context.Background()

	release, _, err := c.gh.Repositories.GetLatestRelease(ctx, owner, repo)
	if err != nil {
		return nil, fmt.Errorf("could not get the latest release: %w", err)
	}

	return newRelease(release), nil
}

// ReleaseByTag returns the release tag of umono-cms/umono; nothing of it is
// verified yet.
func (c *Client) ReleaseByTag(tag string) (*Release, error) {
	ctx := context.Background()

	release, _, err := c.gh.Repositories.GetReleaseByTag(ctx, owner, repo, tag)
	if err != nil {
		return nil, fmt.Errorf("could not get release %s: %w", tag, err)
	}

	return newRelease(release), nil
}

// newRelease returns the release that GitHub's JSON describes.
func newRelease(r *github.RepositoryRelease) *Release {
	assets := make(map[string]string, len(r.Assets))
	for _, asset := range r.Assets {
		assets[asset.GetName()] = asset.GetBrowserDownloadURL()
	}

	return &Release{
		Tag:    r.GetTagName(),
		assets: assets,
	}
}

// archiveName returns the name of the .tar.gz file of this platform
// (runtime.GOOS and runtime.GOARCH), or an error naming the platform and the tag.
func (r *Release) archiveName() (string, error) {
	platformName := platformToAssetName(runtime.GOOS, runtime.GOARCH)

	names := make([]string, 0, len(r.assets))
	for name := range r.assets {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if strings.Contains(name, platformName) && strings.HasSuffix(name, ".tar.gz") {
			return name, nil
		}
	}

	return "", fmt.Errorf("no asset found for platform: %s (%s)", platformName, r.Tag)
}

func extractTarGz(src io.Reader, destDir string) error {
	gzr, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		cleanName := filepath.Clean(header.Name)
		if strings.HasPrefix(cleanName, "..") || strings.HasPrefix(cleanName, "/") {
			return fmt.Errorf("invalid file path in archive: %s", header.Name)
		}

		target := filepath.Join(destDir, cleanName)

		if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(destDir)) {
			return fmt.Errorf("invalid file path in archive: %s", header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}

		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}

			outFile, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}

			if _, err := io.Copy(outFile, tr); err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		}
	}

	return nil
}

func platformToAssetName(os, arch string) string {
	osMap := map[string]string{
		"linux":  "Linux",
		"darwin": "Darwin",
	}

	archMap := map[string]string{
		"amd64": "x86_64",
		"arm64": "arm64",
	}

	osName, ok := osMap[os]
	if !ok {
		osName = strings.Title(os)
	}

	archName, ok := archMap[arch]
	if !ok {
		archName = arch
	}

	return fmt.Sprintf("%s_%s", osName, archName)
}
