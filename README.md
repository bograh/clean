# clean

A terminal UI that finds developer junk and lets you pick what to delete.

It detects your OS (Linux, macOS, Windows, and WSL) and scans for:

| Category | What |
|---|---|
| Node modules | `node_modules` folders (outermost only) |
| JS framework build output | `.next`, `.nuxt`, `.svelte-kit`, `.turbo`, `.parcel-cache`, `.angular` next to a `package.json` |
| Rust build output | `target/` next to a `Cargo.toml` |
| Python caches | `__pycache__` (merged per project), `.pytest_cache`, `.mypy_cache`, `.ruff_cache`, `.tox` |
| Go caches | build/test cache (`GOCACHE`) and module cache (`GOMODCACHE`) |
| Package manager caches | npm, Yarn, pnpm, Bun, pip, uv, Cargo registry, Gradle, Maven |
| Docker | images with no containers, stopped containers, running containers, unused volumes, build cache |

Nothing is selected by default. Running containers and volumes are flagged `!`
because deleting them loses state, and the confirmation screen lists each one.

## Install

```sh
go install github.com/bograh/clean@latest   # from GitHub
go install .                                # from a local checkout
```

This puts a `clean` binary in `$GOBIN` (default `~/go/bin`); make sure that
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
