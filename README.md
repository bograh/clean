# clean

`clean` is a terminal app for developers on Linux, macOS, Windows and WSL. It finds the build output, caches, old toolchains and Docker leftovers that fill up your disk, and you choose what to delete.

## What it does

- **Finds project build output:** `node_modules` (outermost only), `.next`, `.nuxt`, `.svelte-kit`, `.turbo`, `.parcel-cache` and `.angular` next to a `package.json`, and Rust `target/` next to a `Cargo.toml`.
- **Finds git-ignored build folders:** `dist`, `build`, `out`, `bin`/`obj`, `coverage`, `.venv`, `.gradle`, `.terraform`, `.expo`, `.wrangler`, `cmake-build-*` and similar. It lists one only when git ignores the folder and nothing inside it is tracked.
- **Finds Python caches:** `__pycache__` (grouped per project), `.pytest_cache`, `.mypy_cache`, `.ruff_cache` and `.tox`.
- **Finds Go caches:** the build/test cache (`GOCACHE`) and the module cache (`GOMODCACHE`).
- **Finds package manager caches:** npm, Yarn, pnpm, Bun, pip, uv, Conda, the Cargo registry, Gradle, Maven, NuGet, Dart/Flutter pub, Homebrew, Cabal, Composer and Deno, plus the downloads SDKMAN, asdf and Volta keep.
- **Finds other app caches:** every other folder in `~/.cache` (`~/Library/Caches` on macOS, `%TEMP%` on Windows).
- **Finds Electron and browser caches:** the `Cache`, `Code Cache`, `GPUCache`, shader and service-worker caches that Slack, Discord, Teams, VS Code and other Electron apps (and Chromium browsers) keep next to their settings, in every profile and session. Cookies, logins, local storage and settings are left alone. Close the app first.
- **Finds old editor extensions:** versions of VS Code, Cursor, Windsurf and VSCodium extensions (local and remote servers) that an update replaced, and extensions marked as uninstalled. The version listed in the editor's `extensions.json` is always kept.
- **Cleans Linux system files (with sudo):** archived systemd journal logs (the active logs with recent entries are kept), the APT, DNF, Zypper or Pacman package download cache, and disabled snap revisions that snapd keeps for rollback. `clean` runs each system's own command as root, such as `sudo journalctl --vacuum-time=1s`, `sudo apt-get clean` or `sudo snap remove <name> --revision=<rev>`. The confirmation screen lists every command, and sudo asks for your password before anything is deleted. If you don't give it, only the system items are skipped.
- **Empties the trash:** the Linux desktop trash, `~/.Trash` on macOS (your terminal needs Full Disk Access) and the Recycle Bin on Windows. It's marked `!` because the files can't be restored afterwards.
- **Finds old runtime versions:** nvm, fnm and Volta Node versions; rustup toolchains; SDKMAN candidates (Java, Gradle, Maven, Kotlin...); asdf and mise installs; pyenv, rbenv, nodenv and goenv versions; and Go SDKs in `~/sdk` installed with `golang.org/dl`. Your default version, the version on your `PATH` and the active `GOROOT` are always kept. It also finds old VS Code and Cursor server builds that newer ones have replaced.
- **Finds Xcode and Android leftovers:** DerivedData, device support files for old iOS/watchOS/tvOS versions, simulator caches, unavailable simulators, Android emulators and the Android tool cache.
- **Finds unused Docker and Podman resources:** images with no containers, stopped containers, running containers, unused volumes and the Docker build cache.
- **Selects nothing by default.** Running containers and volumes are marked `!` because deleting them loses data, and the confirmation screen lists each one.
- **Shows the space you will actually get back.** Sizes count the disk blocks a file really uses, not its file size. A hardlinked file counts only if every link to it is being deleted, so pnpm's `node_modules` (which link into a shared store) aren't counted twice. After cleaning, `clean` shows your free space before and after.
- **Gives WSL disk space back to Windows.** Deleting files inside WSL frees space in Linux, but the distro's virtual disk on Windows (`ext4.vhdx`) doesn't shrink unless it is sparse. When it holds 1 GB or more of unused space, `clean` tells you. Press `w` to see the numbers and shrink it. WSL has to shut down for this, so `clean` opens a separate PowerShell window that asks you before it runs:

  ```powershell
  wsl --shutdown
  wsl --manage <distro> --set-sparse true   # give space back automatically from now on
  wsl --manage <distro> --compact           # give back what is free now
  ```

  Press `c` instead to copy those commands. `clean --list` prints the same summary.
- **Shows the space Docker Desktop keeps.** Deleting images and volumes frees space inside Docker Desktop's VM, but its disk file on the host (`docker_data.vhdx` on Windows, `Docker.raw` on macOS and Linux) doesn't shrink on its own. After you delete Docker items, if the file holds 1 GB or more beyond what Docker uses, `clean` says so. Press `v` to see the numbers and the commands that shrink it, and `c` to copy them. On macOS and Linux one command trims the VM's free space; on Windows you quit Docker Desktop, shut down WSL and compact the file with `diskpart` from an Administrator PowerShell.
- **Previews safely:** `--dry-run` lets you go through every screen without deleting anything, and `--list` prints the results without opening the interface.

## Usage

```sh
clean                    # scan your home directory
clean ~/Code ~/work      # scan specific folders
clean --dry-run          # go through the interface without deleting anything
clean --list             # print results and exit (no interface)
clean --depth 6          # limit search depth (default 12, 0 = unlimited)
clean --version          # print the version
clean --update           # update to the latest release
```

`clean` shows its version in the header. Each time it starts, it checks GitHub for a newer release while it scans (the check is a line in the scanning list), and when there is one it says so under the header: press `u` to download it (checked against the release's `checksums.txt`) and replace the binary. The new version runs the next time you start `clean`. Pass `--no-update-check` or set `CLEAN_NO_UPDATE_CHECK=1` to turn the check off. Builds without a release version (`go build`, `go install ...@main`) never check.

Keys: `↑/↓` move · `space` select (on a group header: the whole group) · `→/←` expand/collapse ·
`e` expand all · `a` toggle group · `n` select none · `enter` clean · `r` rescan · `q` quit.

The project search skips hidden folders, virtualenvs, `vendor/` and global cache locations. On WSL it also skips the Windows drives mounted under `/mnt`; pass a path such as `/mnt/c/...` to scan one.

## Roadmap

What `clean` doesn't clean yet is listed in [ROADMAP.md](ROADMAP.md).

## Releasing

For maintainers: push a `v*` tag and GitHub Actions runs GoReleaser to build the binaries and publish a GitHub release.

```sh
git tag -a v0.2.0 -m "v0.2.0" && git push origin v0.2.0
```

## Install

### Requirements

| Install method | You need |
|---|---|
| Any method | Linux, macOS, Windows or WSL on an amd64 or arm64 CPU |
| Install script (Linux, macOS) | `curl`, `uname`, `tar` and `sha256sum` or `shasum`; `sudo` only if the install folder isn't writable |
| Install script (Windows) | Windows PowerShell 5.1 or PowerShell 7+ |
| `go install` | Go 1.26.8 or newer, with `$GOBIN` (default `~/go/bin`) on your `PATH` |
| Pre-built binary | A folder on your `PATH` to put `clean` in |

Some scans use tools you may already have. `clean` skips a scan when its tool isn't installed:

| Optional tool | Used for |
|---|---|
| `git` | Finding git-ignored build folders |
| Docker (running) | Docker images, containers, volumes and build cache |
| `podman` | Podman images, containers and volumes |
| `sudo` (Linux) | Cleaning system logs, package caches and snap revisions |
| `journalctl`, `apt-get`/`dnf`/`zypper`/`pacman`, `snap` | Finding and cleaning what each of them owns |
| `xcrun` (Xcode, macOS) | Finding and deleting unavailable simulators |
| PowerShell on Windows (WSL only) | Measuring and shrinking the WSL disk |

### Linux or macOS

```sh
curl -fsSL https://raw.githubusercontent.com/bograh/clean/main/install.sh | sh
```

This downloads the latest release for your OS and CPU, checks its checksum, and installs `clean` to `~/.local/bin`.

- Set `CLEAN_VERSION=v0.1.1` to install a specific version.
- Set `CLEAN_INSTALL_DIR=/usr/local/bin` to install somewhere else. The script uses `sudo` if that folder isn't writable.

### Windows (PowerShell)

```powershell
irm https://raw.githubusercontent.com/bograh/clean/main/install.ps1 | iex
```

This installs `clean.exe` to `%LOCALAPPDATA%\Programs\clean` and adds that folder to your user `PATH`.

- `CLEAN_VERSION` and `CLEAN_INSTALL_DIR` work the same way as on Linux and macOS.
- Set `CLEAN_NO_MODIFY_PATH=1` to leave your `PATH` unchanged.

### With Go

```sh
go install github.com/bograh/clean@latest   # from GitHub
go install .                                # from a local checkout
```

`go install` puts the `clean` binary in `$GOBIN` (default `~/go/bin`). Make sure that folder is on your `PATH`.

### Pre-built binary

Download the archive for your OS and CPU (Linux, macOS or Windows; amd64 or arm64) from [Releases](https://github.com/bograh/clean/releases), extract it, and put `clean` in a folder on your `PATH`.
