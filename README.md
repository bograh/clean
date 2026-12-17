# clean

A terminal UI that finds developer junk and lets you pick what to delete.

It detects your OS (Linux, macOS, Windows, and WSL) and scans for:

| Category | What |
|---|---|
| Node modules | `node_modules` folders (outermost only) |
| JS framework build output | `.next`, `.nuxt`, `.svelte-kit`, `.turbo`, `.parcel-cache`, `.angular` next to a `package.json` |
| Git-ignored build output | `dist`, `build`, `out`, `bin`/`obj`, `coverage`, `.venv`, `.gradle`, `.terraform`, `.expo`, `.wrangler`, `cmake-build-*`... only when git ignores the folder and nothing inside it is tracked |
| Rust build output | `target/` next to a `Cargo.toml` |
| Python caches | `__pycache__` (merged per project), `.pytest_cache`, `.mypy_cache`, `.ruff_cache`, `.tox` |
| Go caches | build/test cache (`GOCACHE`) and module cache (`GOMODCACHE`) |
| Package manager caches | npm, Yarn, pnpm, Bun, pip, uv, Cargo registry, Gradle, Maven |
| Other app caches | every other folder in `~/.cache` (`~/Library/Caches` on macOS; `%TEMP%` on Windows) |
| Old runtime versions | nvm Node versions, rustup toolchains, mise and pyenv installs that aren't your default or active version; superseded VS Code/Cursor server builds |
| Docker | images with no containers, stopped containers, running containers, unused volumes, build cache |

Nothing is selected by default. Running containers and volumes are flagged `!`
because deleting them loses state, and the confirmation screen lists each one.

## Install

On Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/bograh/clean/main/install.sh | sh
```

This downloads the latest release for your OS and CPU, verifies its checksum,
and installs `clean` to `~/.local/bin`. Set `CLEAN_VERSION=v0.1.1` to pin a
version or `CLEAN_INSTALL_DIR=/usr/local/bin` to install elsewhere (uses sudo
if the directory is not writable).

On Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/bograh/clean/main/install.ps1 | iex
```

This installs `clean.exe` to `%LOCALAPPDATA%\Programs\clean` and adds it to your
user PATH. It honours `CLEAN_VERSION` and `CLEAN_INSTALL_DIR` the same way; set
`CLEAN_NO_MODIFY_PATH=1` to leave PATH alone.

With Go:

```sh
go install github.com/bograh/clean@latest   # from GitHub
go install .                                # from a local checkout
```

Or download a pre-built binary for Linux, macOS or Windows (amd64/arm64) from
[Releases](https://github.com/bograh/clean/releases), extract it, and put
`clean` somewhere on your `PATH`.

`go install` puts a `clean` binary in `$GOBIN` (default `~/go/bin`); make sure that
directory is on your `PATH`.

## Usage

```sh
clean                    # scan your home directory
clean ~/Code ~/work      # scan specific roots
clean --dry-run          # walk through the UI without deleting anything
clean --list             # print results and exit (no TUI)
clean --depth 6          # limit search depth (default 12, 0 = unlimited)
```

Keys: `↑/↓` move · `space` select (on a group header: whole group) · `→/←` expand/collapse ·
`e` expand all · `a` toggle group · `n` select none · `enter` clean · `r` rescan · `q` quit.

The project search skips hidden directories, virtualenvs, `vendor/`, global
cache locations, and on WSL the mounted Windows drives under `/mnt`. Pass
`/mnt/c/...` as a root explicitly to scan those.

## Releasing

Push a `v*` tag and GitHub Actions runs GoReleaser to build binaries and
publish a GitHub release:

```sh
git tag -a v0.2.0 -m "v0.2.0" && git push origin v0.2.0
```
