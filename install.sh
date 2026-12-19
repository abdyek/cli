#!/bin/sh
set -e

# Umono CLI Installer
# Usage: curl -fsSL https://umono.io/install.sh | sh

REPO="umono-cms/cli"
INSTALL_DIR="$HOME/.local/bin"
BINARY_NAME="umono"

# Every request of the script goes to GitHub: the API to find the latest
# release, github.com to download its files. UMONO_INSTALL_BASE_URL sends
# both to another address, which serves them under the same paths. The tests
# use it to run the script against a fake release server.
API_URL="https://api.github.com"
GITHUB_URL="https://github.com"
if [ -n "${UMONO_INSTALL_BASE_URL:-}" ]; then
    API_URL="${UMONO_INSTALL_BASE_URL%/}"
    GITHUB_URL="${UMONO_INSTALL_BASE_URL%/}"
fi
RELEASES_URL="${GITHUB_URL}/${REPO}/releases"

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[0;33m'
NC='\033[0m' # No Color

info() {
    printf "${GREEN}==>${NC} %s\n" "$1"
}

warn() {
    printf "${YELLOW}warning:${NC} %s\n" "$1"
}

error() {
    printf "${RED}error:${NC} %s\n" "$1" >&2
    exit 1
}

# Detect OS
detect_os() {
    case "$(uname -s)" in
        Linux*)  echo "linux" ;;
        Darwin*) echo "darwin" ;;
        *)       error "Unsupported operating system: $(uname -s)" ;;
    esac
}

# Detect architecture
detect_arch() {
    case "$(uname -m)" in
        x86_64)  echo "amd64" ;;
        amd64)   echo "amd64" ;;
        arm64)   echo "arm64" ;;
        aarch64) echo "arm64" ;;
        *)       error "Unsupported architecture: $(uname -m)" ;;
    esac
}

# Get latest release version from GitHub. The tag is read from "tag_name",
# whether the JSON is on one line or on many.
get_latest_version() {
    if command -v curl > /dev/null 2>&1; then
        curl -fsSL "${API_URL}/repos/${REPO}/releases/latest"
    elif command -v wget > /dev/null 2>&1; then
        wget -qO- "${API_URL}/repos/${REPO}/releases/latest"
    else
        error "curl or wget is required"
    fi | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1
}

# Download file
download() {
    url="$1"
    output="$2"
    
    if command -v curl > /dev/null 2>&1; then
        curl -fsSL "$url" -o "$output"
    elif command -v wget > /dev/null 2>&1; then
        wget -q "$url" -O "$output"
    else
        error "curl or wget is required"
    fi
}

# Print the SHA-256 of a file. sha256sum is on Linux, shasum on macOS.
sha256() {
    if command -v sha256sum > /dev/null 2>&1; then
        sha256sum "$1" | awk '{ print $1 }'
    else
        shasum -a 256 "$1" | awk '{ print $1 }'
    fi
}

# Check the archive against its line in checksums.txt. An archive without a
# line, or with a line that does not match, is not installed.
verify_archive() {
    archive="$1"
    name="$2"
    checksums="$3"

    expected=$(awk -v name="$name" '$2 == name { print $1; exit }' "$checksums")
    if [ -z "$expected" ]; then
        error "checksums.txt of ${VERSION} has no line for ${name}"
    fi
    actual=$(sha256 "$archive")
    if [ "$actual" != "$expected" ]; then
        error "${name} does not match its checksum in checksums.txt of ${VERSION}"
    fi
}

# Check if directory is in PATH
check_path() {
    case ":$PATH:" in
        *":$1:"*) return 0 ;;
        *) return 1 ;;
    esac
}

main() {
    info "Installing Umono CLI..."
    
    OS=$(detect_os)
    ARCH=$(detect_arch)
    
    info "Detected platform: ${OS}/${ARCH}"

    if ! command -v sha256sum > /dev/null 2>&1 && ! command -v shasum > /dev/null 2>&1; then
        error "sha256sum or shasum is required"
    fi
    
    # Get latest version
    VERSION=$(get_latest_version)
    if [ -z "$VERSION" ]; then
        error "Failed to get latest version"
    fi

    # The tag goes into the addresses and the names of the files, so nothing
    # but a version is accepted.
    case "$VERSION" in
        v[0-9]*) ;;
        *) error "Unexpected tag of the latest release: ${VERSION}" ;;
    esac
    case "$VERSION" in
        *[!0-9A-Za-z.+-]*) error "Unexpected tag of the latest release: ${VERSION}" ;;
    esac
    
    info "Latest version: ${VERSION}"
    
    # Build download URL
    ARCHIVE_NAME="umono-cli_${VERSION}_${OS}_${ARCH}.tar.gz"
    DOWNLOAD_URL="${RELEASES_URL}/download/${VERSION}/${ARCHIVE_NAME}"
    
    # Create temp directory
    TMP_DIR=$(mktemp -d)
    trap 'rm -rf "$TMP_DIR"' EXIT
    
    # checksums.txt of the release holds the SHA-256 of every archive.
    info "Downloading checksums.txt..."
    download "${RELEASES_URL}/download/${VERSION}/checksums.txt" "$TMP_DIR/checksums.txt" ||
        error "Failed to download checksums.txt of ${VERSION}"

    # Download
    info "Downloading ${ARCHIVE_NAME}..."
    download "$DOWNLOAD_URL" "$TMP_DIR/archive.tar.gz" ||
        error "Failed to download ${ARCHIVE_NAME}"

    # Verify the archive before anything is extracted from it
    verify_archive "$TMP_DIR/archive.tar.gz" "$ARCHIVE_NAME" "$TMP_DIR/checksums.txt"
    info "Checksum verified: ${ARCHIVE_NAME}"
    
    # Extract
    info "Extracting..."
    tar -xzf "$TMP_DIR/archive.tar.gz" -C "$TMP_DIR"
    
    # Install
    info "Installing to ${INSTALL_DIR}..."
    mkdir -p "$INSTALL_DIR"
    mv "$TMP_DIR/$BINARY_NAME" "$INSTALL_DIR/$BINARY_NAME"
    chmod +x "$INSTALL_DIR/$BINARY_NAME"
    
    # Verify installation
    printf "\n"
    info "Umono CLI installed successfully!"
    printf "\n"
    echo "  Version: ${VERSION}"
    echo "  Path:    ${INSTALL_DIR}/${BINARY_NAME}"
    printf "\n"
    
    # Check PATH
    if ! check_path "$INSTALL_DIR"; then
        warn "$INSTALL_DIR is not in your PATH"
        printf "\n"
        echo "Add this to your shell config (~/.bashrc, ~/.zshrc, etc.):"
        printf "\n"
        echo "  export PATH=\"\$HOME/.local/bin:\$PATH\""
        printf "\n"
        echo "Then restart your terminal or run: source ~/.bashrc"
        printf "\n"
    else
        echo "Get started:"
        echo "  umono create my-website"
        printf "\n"
    fi
}

main
