package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/umono-cms/cli/internal/project"
)

var upgradeAllowThemeBreak bool

var upgradeCmd = &cobra.Command{
	Use:   "upgrade",
	Short: "Upgrade Umono to the latest version",
	Long: `Upgrade the current Umono installation to the latest release.

This command will:
  - Check for the latest Umono release
  - Stop if the project is already on the latest release; nothing is downloaded
  - Verify the release's signature and checksums; an unverified release is not installed
  - Stop if an installed theme is outside the new Theme API range (--allow-theme-break to go on)
  - Stop if an earlier upgrade waits for the site to restart, or the site is applying an automatic update
  - Download the release for your platform into .cli/update-download in the project
  - Rehearse the upgrade with the new binary (check): a failed migration or a database older than v0.10 stops it and nothing is changed
  - Replace the binary and umono.json, keep the old ones as umono.previous and umono.json.previous, and write .update-pending
  - Ask you to restart Umono: the new version runs only after a restart, and rolls back to the previous one if it cannot start

Your database (umono.db) and configuration (.env) will be preserved.

Example:
  cd my-project
  umono upgrade`,
	ValidArgsFunction: cobra.NoFileCompletions,
	Run:               runUpgrade,
}

func init() {
	rootCmd.AddCommand(upgradeCmd)
	upgradeCmd.Flags().BoolVar(&upgradeAllowThemeBreak, "allow-theme-break", false, "Upgrade even if an installed theme would not work with the new Umono")
}

func runUpgrade(cmd *cobra.Command, args []string) {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to get current directory: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("🔄 Checking for updates...")

	if _, err := project.Upgrade(wd, upgradeAllowThemeBreak); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
