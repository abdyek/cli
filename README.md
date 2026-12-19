# Umono CLI

Command-line interface for the Umono content management system.

## Installation

Install with a single command:

```bash
curl -fsSL https://umono.io/install.sh | sh
```

The installer verifies the archive with `checksums.txt` of the release and installs nothing if it does not match. If [minisign](https://jedisct1.github.io/minisign/) is installed, it also verifies the signature of `checksums.txt` with the release key of Umono, and installs nothing without a valid signature. Without minisign it installs the CLI, says that the signature was not verified and shows how to verify it by hand. The script is [`install.sh`](install.sh) in this repository.

### Supported Platforms

| OS | Architecture |
|----|--------------|
| Linux | amd64, arm64 |
| macOS | amd64, arm64 |

### Installation Directory

The CLI is installed to `~/.local/bin` by default.

If this directory is not in your PATH, add the following line to your shell configuration file (`.bashrc`, `.zshrc`, etc.):

```bash
export PATH="$HOME/.local/bin:$PATH"
```

Then restart your terminal or run:

```bash
source ~/.bashrc  # or ~/.zshrc
```

## Shell Completion

`umono completion <shell>` prints the completion script of bash, zsh or fish. The installer does not set up completion and the CLI never edits your shell files: load the script yourself as below, then open a new terminal.

The script does not hold the list of commands. It asks the CLI on every completion, so it stays up to date when the CLI is upgraded and never needs to be generated again.

### bash

The script needs the `bash-completion` package. Without it, the script loads, but every completion fails with `_get_comp_words_by_ref: command not found`. Install it with your package manager, for example `sudo apt install bash-completion` or `sudo dnf install bash-completion`.

Then add this line to `~/.bashrc`:

```bash
source <(umono completion bash)
```

### zsh

Completion must be enabled in `~/.zshrc`. If it is not, add this line first:

```zsh
autoload -U compinit; compinit
```

Then add this line after it:

```zsh
source <(umono completion zsh)
```

### fish

Write the script to fish's completion directory, which fish loads by itself:

```fish
mkdir -p ~/.config/fish/completions
umono completion fish > ~/.config/fish/completions/umono.fish
```

## Quick Start

Create a new website:

```bash
umono create my-website
```

`umono create` installs the latest release, and only when its signature verifies. `--version` installs another release instead:

```bash
umono create --version v0.10.3 my-old-website
```

Releases older than v0.11.0 have no signature. `umono create` installs one only when `--version` names it, says that it is installed without a signature, and still verifies its archive with the release's `checksums.txt`. Without `--version` the signature is always required.

A site of v0.11.0 or later sends regular requests to GitHub to check for Umono updates. `umono create` says so at the end of its output. The check can be turned off in the admin panel; see [Automatic updates](https://docs.umono.dev/getting-started/automatic-updates/).

## Upgrade

Run in the project root to move the site to the latest Umono release:

```bash
umono upgrade
```

It replaces the Umono binary and `umono.json`, which tells the CLI the release's minimum CLI version and Theme API range. `umono.db`, `.env`, `uploads/` and `themes/` are kept.

The old binary and `umono.json` stay next to the new ones as `umono.previous` and `umono.json.previous`, in place of those of an earlier upgrade. The CLI also writes `.update-pending`, the marker of an upgrade that is not confirmed yet. The new version runs only after Umono is restarted (`umono restart`). It removes the marker once it serves; if it cannot start, it puts the previous binary and `umono.json` back and the site runs the previous version. A site upgraded from a version older than v0.11.0 cannot show that it went back, so check the version on the About page of the admin panel after the restart.

The CLI does not know which installed theme is active, so before replacing anything it checks every theme under `themes/` against the new release's Theme API range. If a theme is outside the range, or its `built.toml` cannot be read, the upgrade stops and lists them. `--allow-theme-break` upgrades anyway and only lists them; an active theme among them stops working and its pages render with the fallback.

Before anything is replaced, the new binary rehearses the upgrade. The CLI downloads the release into `.cli/update-download/` in the project and runs the new binary there with `check`: it tries the pending migrations on a copy of the database. If a migration fails, the upgrade stops, names the migration and its error, and changes nothing. A database older than v0.10 also stops it: move the site to the latest v0.10 patch first, as [Upgrading from before v0.10](https://docs.umono.dev/upgrading/before-v0-10/) tells. No flag skips the rehearsal, and `--allow-theme-break` does not affect it. `.cli/update-download/` is removed when the command ends.

`umono upgrade` does not run while the site is applying an automatic update, and asks you to run it again later. It also does not run while an earlier upgrade waits for the site to restart (`.update-pending`): restart Umono first.

## Themes

`umono theme` holds the commands of theme development.

### Create a theme project

```bash
umono theme create new-theme
```

This creates the directory `new-theme` with:

```
new-theme/
  theme.toml
  assets/
    theme.css      # Umono's default look, the starting point of the theme
  .gitignore       # .dev/ and dist/
  .dev/
    contracts/     # the contract of theme.toml, fetched from umono.dev
```

The questions can be answered with flags. A flag that is given is not asked:

| Flag | `theme.toml` key | Required |
| --- | --- | --- |
| `--id` | `id`, `org/id` | Yes |
| `--name` | `name` | Yes |
| `--contract` | `contract`, `org/id@vMAJOR.MINOR` | Yes |
| `--version` | `version`, `0.1.0` by default | No |
| `--description` | `description` | No |
| `--license` | `license`, an SPDX expression | No |
| `--homepage` | `homepage`, an `https://` URL | No |
| `--repository` | `repository`, an `https://` URL | No |
| `--author-name` | `[[authors]] name` | No |
| `--author-url` | `[[authors]] url`, an `https://` URL | No |

With `--no-input`, or when standard input is not a terminal, nothing is asked and a missing required flag is an error:

```bash
umono theme create new-theme --id acme/minimal --name "Minimal" --contract umono/blog@v0.1 --no-input
```

- An existing file or directory with the project's name is never overwritten.
- If the contract cannot be fetched, the project is still created with a warning. `umono theme dev` and `umono theme build` fetch it when it is missing.
- `create` does not write a `LICENSE` file. With `--license`, it reminds you to add the license text to the project root.

### Develop a theme

Run in the theme project:

```bash
umono theme dev
```

Open http://localhost:8990. Pages are served by a Umono in `.dev/server`, behind the dev proxy, with the theme of the project. The admin panel at http://localhost:8990/admin needs no login. Create pages there and bind them to the layouts of the contract: `.dev/server` starts with an empty database and keeps it between runs.

- The first run fetches the contract of `theme.toml` when it is missing, and sets `.dev/server` up with the latest Umono release and the account `admin`/`admin`. After that, `dev` works offline.
- `.dev/server` is never updated by itself. When its Theme API differs from the CLI's, `dev` warns. `umono theme dev --update-server` updates it to the latest release and keeps its database. To start over, delete `.dev/server`.
- A change of `assets/theme.css` swaps the stylesheet without a reload. Other changes under `assets/` and changes of `attributes.toml` and `theme.toml` reload the page. The checks of `build` run on every change, and their errors and warnings show in an overlay on the page.
- When the contract in `theme.toml` changes, its file is fetched when missing and `.dev/server` restarts with it.
- The proxy listens on port 8990. Choose another with `--port`, for example `umono theme dev --port 7000`.

### Build a theme

Run in the theme project:

```bash
umono theme build
```

The theme is checked and built into `dist/{org}_{id}_{version}.umono-theme`, for example `dist/acme_minimal_0.1.0.umono-theme`. The file is a zip with:

- `built.toml`: the values of `theme.toml`, with `theme-api-version` and `built-at`
- `contract.toml`: the contract of `theme.toml`, from `.dev/contracts/` (fetched from umono.dev when missing)
- `assets/`: the canonical `theme.css` and the other assets
- `checksums.json`
- `attributes.toml` and `LICENSE`, when the project has them

`theme-api-version` is detected, never written by hand. The build prints it with its reasons:

```
theme-api-version: 1
  ← LICENSE        pkg.license (API 1)
  ← theme_api_min  1
```

- A failed check stops the build and leaves `dist/` untouched.
- Empty directories under `assets/` are skipped.
- Comments do not go into the package. For a comment starting with `/*!`, the build warns you to move the note to `LICENSE`.
- The CLI does not compile CSS. If your CSS needs a compiler, compile it into `assets/theme.css` yourself before the build, and keep its sources outside `assets/`, for example in `src/`: everything under `assets/` goes into the package.

### Install a theme

Run in the root of a Umono project (v0.9 or later), the directory with `umono.json`:

```bash
umono theme install ~/umono-themes/acme_minimal_0.1.0.umono-theme
```

The theme is checked with the same checks Umono runs when it activates a theme, and installed as `themes/{org}/{id}/{version}/` with read-only files. Activate it in the admin panel. `install` works offline: the checks against umono.dev and the database run on activation.

| Flag | Effect |
| --- | --- |
| `--force` | Reinstall an installed version. The installed theme is not touched: the package waits in `themes-pending/{org}/{id}/{version}/` until the reinstall is approved in the admin panel. |
| `--allow-incompatible-api` | Install a theme whose `theme-api-version` is outside the range of this Umono (`theme_api_min` to `theme_api_current` in `umono.json`). It cannot be activated until Umono supports it. |

A theme with a `theme-api-version` newer than the CLI knows is refused even with `--allow-incompatible-api`: the CLI cannot verify it. Upgrade the CLI.

## Requirements

- `curl` or `wget` (for installation)
- Linux or macOS

## License

See the [GitHub repository](https://github.com/umono-cms/cli) for details.
