package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/umono-cms/cli/internal/project"
	"golang.org/x/term"
)

var createCmd = &cobra.Command{
	Use:   "create <project-name>",
	Short: "Create a new project",
	Long: `Create a new Umono CMS project with the latest release.

This command will:
  - Download the latest Umono release for your platform
  - Verify the release's signature and checksums; an unverified release is not installed
  - Extract it to a new directory
  - Set up initial configuration with your credentials

Example:
  umono create my-project
  cd my-project
  umono up`,
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: cobra.NoFileCompletions,
	Run:               runCreate,
}

func init() {
	rootCmd.AddCommand(createCmd)
}

// promptRequiredLine prints prompt, reads a line via readLine, and retries
// with warnMsg while the trimmed result is empty.
func promptRequiredLine(prompt, warnMsg string, readLine func() string) string {
	for {
		fmt.Print(prompt)
		value := strings.TrimSpace(readLine())

		if value == "" {
			fmt.Println(warnMsg)
			continue
		}

		return value
	}
}

func runCreate(cmd *cobra.Command, args []string) {
	projectName := args[0]

	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to get working directory: %v\n", err)
		os.Exit(1)
	}
	projectPath := filepath.Join(wd, projectName)

	err = os.Mkdir(projectPath, 0o755)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create project directory: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("📦 Creating new Umono project: '%s'\n", projectName)
	fmt.Printf("   Configure root account credentials (you can change these later)\n\n")

	username := promptRequiredLine("Username: ", "   ⚠️  Username cannot be empty", func() string {
		var usernameInput string
		fmt.Scanln(&usernameInput)
		return usernameInput
	})

	password := promptRequiredLine("Password: ", "   ⚠️  Password cannot be empty", func() string {
		passwordBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to read password: %v\n", err)
			os.Exit(1)
		}
		fmt.Println()
		return string(passwordBytes)
	})

	var port string
	for {
		fmt.Print("Port [8999]: ")
		var portInput string
		fmt.Scanln(&portInput)
		portInput = strings.TrimSpace(portInput)

		if portInput == "" {
			port = "8999"
			break
		}

		portNum, err := strconv.Atoi(portInput)
		if err != nil {
			fmt.Println("   ⚠️  Please enter a valid number")
			continue
		}

		if portNum < 1 || portNum > 65535 {
			fmt.Println("   ⚠️  Port must be between 1 and 65535")
			continue
		}

		if portNum < 1024 {
			fmt.Println("   ⚠️  Ports below 1024 require root privileges")
			continue
		}

		port = portInput
		break
	}
	fmt.Println()

	err = project.Create(cmd, project.Project{
		Username: username,
		Password: password,
		Path:     projectPath,
		Port:     port,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("✅ Project '%s' created successfully!\n\n", projectName)
	fmt.Println("Next steps:")
	fmt.Printf("  cd %s\n", projectName)
	fmt.Println("  umono up")
	fmt.Println()
}
