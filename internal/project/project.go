package project

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/umono-cms/cli/internal/compatibility"
	"github.com/umono-cms/cli/internal/confed"
	"github.com/umono-cms/cli/internal/download"
	"github.com/umono-cms/cli/internal/umonoproject"
	crypto "github.com/umono-cms/crypto"
	"golang.org/x/crypto/bcrypt"
)

type Project struct {
	Username string
	Password string
	Path     string
	Port     string

	// Version names the release to install, like "v0.10.3"; the latest
	// release when it is empty.
	Version string
}

// Create creates project with download.NewClient, tells cmd's output when
// the release is installed without a signature, and returns the tag of the
// installed release.
func Create(cmd *cobra.Command, project Project) (string, error) {
	return install(download.NewClient(), project, cmd.OutOrStdout())
}

// CreateWith creates project with the release of client that
// project.Version names, or with the latest release when it is empty.
//
// The release is installed only when its checksums.txt verifies with its
// signature for its tag and its umono.json and its archive verify with
// checksums.txt. Otherwise nothing is installed or changed. The one
// exception is a release older than v0.11.0 that project.Version names: it
// has no signature, so its signature and the line of its umono.json in
// checksums.txt are not looked for, and only its archive is verified with
// checksums.txt. Without project.Version the signature is looked for even
// when the latest release is older than v0.11.0.
func CreateWith(client *download.Client, project Project) error {
	return createWith(client, project, os.Stdout)
}

// createWith runs install without its tag.
func createWith(client *download.Client, project Project, w io.Writer) error {
	_, err := install(client, project, w)
	return err
}

// install runs CreateWith, tells w when the release is installed without a
// signature, and returns the tag of the installed release.
func install(client *download.Client, project Project, w io.Writer) (string, error) {
	verified, err := createRelease(client, project.Version, w)
	if err != nil {
		return "", err
	}

	result := compatibility.Check(verified.Manifest, verified.Tag)
	if !result.Compatible {
		return "", fmt.Errorf("%s", compatibility.FormatIncompatibleError(result))
	}

	if err := client.DownloadAndExtract(verified, project.Path); err != nil {
		return "", err
	}

	hashedUsername, err := hashData(project.Username)
	if err != nil {
		return "", fmt.Errorf("failed to hash Username: %w", err)
	}

	hashedPassword, err := hashData(project.Password)
	if err != nil {
		return "", fmt.Errorf("failed to hash Password: %w", err)
	}

	secretKey, err := crypto.GenerateKey()
	if err != nil {
		return "", fmt.Errorf("failed to generate UMONO_SECRET: %w", err)
	}

	envEditor := confed.NewEnvEditor()
	if err := envEditor.Read(filepath.Join(project.Path, ".env.example")); err != nil {
		return "", fmt.Errorf("failed to read .env.example: %w", err)
	}

	err = envEditor.PrependValue("UMONO_SECRET", secretKey.String()).
		SetValue("APP_ENV", "prod").
		SetValue("SESSION_DRIVER", "memory").
		AddBlankLine().
		SetValue("PORT", project.Port).
		SetValue("DSN", "umono.db").
		AddBlankLine().
		SetValue("USERNAME", "").
		SetValue("PASSWORD", "").
		AddBlankLine().
		SetValue("HASHED_USERNAME", base64.StdEncoding.EncodeToString([]byte(hashedUsername))).
		SetValue("HASHED_PASSWORD", base64.StdEncoding.EncodeToString([]byte(hashedPassword))).
		Write(filepath.Join(project.Path, ".env"))
	if err != nil {
		return "", fmt.Errorf("failed to write .env: %w", err)
	}

	return verified.Tag, nil
}

// createRelease returns the release that umono create installs, verified:
// the latest release when version is "", otherwise the release that version
// names. A release older than firstSignedRelease that version names is
// verified without a signature (download.Client.VerifyUnsigned), and w is
// told so. Every other release is verified with its signature.
func createRelease(client *download.Client, version string, w io.Writer) (*download.VerifiedRelease, error) {
	if version == "" {
		release, err := client.LatestRelease()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch release: %w", err)
		}
		return client.Verify(release)
	}

	tag, err := ReleaseTag(version)
	if err != nil {
		return nil, err
	}

	release, err := client.ReleaseByTag(tag)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch release: %w", err)
	}
	if release.Tag != tag {
		return nil, fmt.Errorf("GitHub returned the release %s for %s", release.Tag, tag)
	}

	if !unsignedRelease(tag) {
		return client.Verify(release)
	}

	fmt.Fprintf(w, "⚠️  %s is older than %s, the first signed release: it is installed without a signature. Its archive is still verified with checksums.txt.\n", tag, firstSignedRelease)
	return client.VerifyUnsigned(release)
}

// Upgrade upgrades the project at projectPath to the latest Umono release
// and tells the standard output what follows the upgrade.
func Upgrade(projectPath string, allowThemeBreak bool) (bool, error) {
	return upgrade(download.NewClient(), projectPath, allowThemeBreak, os.Stdout)
}

// restartNotice tells that the upgrade runs only after a restart.
const restartNotice = "🔁 Restart Umono to run the new version, for example with: umono restart"

// unversionedNotice is told after restartNotice when the project's
// umono.json had no version before the upgrade: the project was older than
// v0.11.0, and its previous binary does not know .update-pending.
const unversionedNotice = "⚠️  This project ran a Umono older than v0.11.0. If the new version cannot start, the site returns to the previous version and cannot show that it did. After the restart, check the version on the About page of the admin panel."

// upgrade runs UpgradeWith. When the release was installed, it tells w that
// the upgrade is complete and Umono must be restarted, and, for a project
// whose umono.json had no version, unversionedNotice.
func upgrade(client *download.Client, projectPath string, allowThemeBreak bool, w io.Writer) (bool, error) {
	before, err := umonoproject.Detect(projectPath)
	unversioned := err == nil && before.Version == nil

	upgraded, err := UpgradeWith(client, projectPath, allowThemeBreak)
	if err != nil || !upgraded {
		return upgraded, err
	}

	fmt.Fprintln(w, "✅ Upgrade completed successfully!")
	fmt.Fprintln(w, restartNotice)
	if unversioned {
		fmt.Fprintln(w, unversionedNotice)
	}
	return true, nil
}

// UpgradeWith upgrades the project at projectPath to the latest release of
// client.
//
// The release is installed only when its checksums.txt verifies with its
// signature for its tag and its umono.json and its archive verify with
// checksums.txt. Otherwise nothing is installed or changed.
//
// Before the archive is downloaded, the installed themes are checked against
// the Theme API range of the verified umono.json: a theme that the release
// would not activate stops the upgrade, unless allowThemeBreak is set. The
// umono.json of the archive is not checked again.
//
// Before any file of the release is downloaded, the version field of the
// project's umono.json is compared with the tag of the latest release. When
// the installed version is the same or newer, nothing is downloaded or
// verified, UpgradeWith says so and returns false. A project without the
// field is older than v0.11.0 and is upgraded. A field that is not a version
// is an error.
//
// projectPath is made absolute first, so the download directory, the lock,
// .update-pending and the rehearsal use the same path whatever the working
// directory: the new binary runs with the project as its working directory,
// and a relative path to it would be resolved from there.
//
// A project with an .update-pending, an upgrade that waits for the site to
// restart, is ErrRestartPending before anything is downloaded.
//
// The archive is downloaded and extracted into .cli/update-download of the
// project, which is removed before the download and when UpgradeWith
// returns. Then UpgradeWith takes the update lock (ErrUpdateLocked when
// another process holds it), looks for .update-pending again and rehearses
// the upgrade: the new binary runs in check mode in the project (rehearse).
// Only a passed rehearsal replaces the binary and umono.json. The old ones
// are kept as umono.previous and umono.json.previous, and .update-pending is
// written with the version of the release and, with allowThemeBreak,
// "allow_theme_break": true (applyRelease). The lock is held until the
// marker is written.
//
// It returns whether the release was installed.
func UpgradeWith(client *download.Client, projectPath string, allowThemeBreak bool) (bool, error) {
	projectPath, err := filepath.Abs(projectPath)
	if err != nil {
		return false, fmt.Errorf("failed to resolve the project directory: %w", err)
	}

	installed, err := umonoproject.Detect(projectPath)
	if err != nil {
		return false, err
	}
	binaryPath := findBinaryPath(projectPath)
	if binaryPath == "" {
		return false, fmt.Errorf("no Umono binary found in %s", projectPath)
	}
	if err := checkPending(projectPath); err != nil {
		return false, err
	}

	release, err := client.LatestRelease()
	if err != nil {
		return false, fmt.Errorf("failed to fetch release: %w", err)
	}

	fmt.Printf("📦 Latest version: %s\n", release.Tag)

	switch cmp, err := compareInstalled(installed, release.Tag); {
	case err != nil:
		return false, err
	case cmp == 0:
		fmt.Printf("✅ Umono is up to date (%s)\n", *installed.Version)
		return false, nil
	case cmp > 0:
		fmt.Printf("✅ The installed Umono %s is newer than the latest release %s; nothing to upgrade\n", *installed.Version, release.Tag)
		return false, nil
	}

	verified, err := client.Verify(release)
	if err != nil {
		return false, err
	}

	result := compatibility.Check(verified.Manifest, verified.Tag)
	if !result.Compatible {
		return false, fmt.Errorf("%s", compatibility.FormatIncompatibleError(result))
	}

	if err := checkInstalledThemes(projectPath, verified.Manifest, allowThemeBreak, os.Stdout); err != nil {
		return false, err
	}

	downloadDir := filepath.Join(projectPath, cliDir, updateDownloadName)
	if err := os.RemoveAll(downloadDir); err != nil {
		return false, fmt.Errorf("failed to remove %s: %w", downloadDir, err)
	}
	defer removeDownloadDir(projectPath)

	if err := client.DownloadAndExtract(verified, downloadDir); err != nil {
		return false, err
	}

	newBinaryPath := findBinaryPath(downloadDir)
	if newBinaryPath == "" {
		return false, fmt.Errorf("no binary found in downloaded release")
	}

	unlock, err := lockUpdate(projectPath)
	if err != nil {
		return false, err
	}
	defer unlock()

	if err := checkPending(projectPath); err != nil {
		return false, err
	}

	if err := rehearse(projectPath, newBinaryPath); err != nil {
		return false, err
	}

	marker := pendingMarker{Version: strings.TrimPrefix(verified.Tag, "v"), AllowThemeBreak: allowThemeBreak}
	if err := applyRelease(projectPath, downloadDir, marker); err != nil {
		return false, err
	}
	return true, nil
}

const (
	// cliDir is the directory of a project that holds the files of the CLI.
	cliDir = ".cli"
	// updateDownloadName is the directory under cliDir that umono upgrade
	// downloads and extracts the release into and runs its rehearsal from.
	// Its name is fixed, so an interrupted upgrade leaves at most one.
	updateDownloadName = "update-download"
)

// removeDownloadDir removes .cli/update-download of projectDir, and .cli
// when nothing else is left in it.
func removeDownloadDir(projectDir string) {
	os.RemoveAll(filepath.Join(projectDir, cliDir, updateDownloadName))
	os.Remove(filepath.Join(projectDir, cliDir))
}

func findBinaryPath(dir string) string {
	candidates := []string{"umono", "umono-darwin-amd64", "umono-darwin-arm64", "umono-linux-amd64", "umono-linux-arm64"}

	for _, name := range candidates {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}

	return ""
}

func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	sourceInfo, err := sourceFile.Stat()
	if err != nil {
		return err
	}

	destFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, sourceInfo.Mode())
	if err != nil {
		return err
	}
	defer destFile.Close()

	_, err = io.Copy(destFile, sourceFile)
	return err
}

func hashData(data string) (string, error) {
	hashedData, err := bcrypt.GenerateFromPassword([]byte(data), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hashedData), nil
}
