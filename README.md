# upall

`upall` is a cross-platform CLI that updates the package managers and developer tools installed on your machine with one command.

It runs on **Windows, macOS, and Linux** as a single binary.

> **Honest promise:** `upall` updates *what it can detect safely* — not literally every file on your computer. See [Safety & limitations](#safety--limitations).

## Why

Keeping a machine up to date usually means remembering a pile of commands: `winget upgrade --all`, `brew upgrade`, `apt upgrade`, `npm update -g`, `rustup update`, `pipx upgrade-all`, and so on. `upall` detects which of those tools you actually have and runs the right update commands for you.

## Features

- **One command** to update detected system package managers and dev tools
- **Cross-platform**: Windows, macOS, Linux
- **Safe by default where it matters**: dry-run mode, explicit target selection, and no firmware/OS auto-install surprises
- **No daemon, no config required**: it inspects your `PATH` and runs native update commands
- **Extensible**: add a new updater in `internal/updaters/`
- **Transparent**: shows the exact command it runs for each updater

## Install

### Prebuilt binaries

Download a binary from the [Releases](https://github.com/hellenicdev/upall/releases) page (when available) and put it on your `PATH`.

### Build from source (Go 1.22+)

```sh
go install github.com/hellenicdev/upall/cmd/upall@v0.1.0
```

> Use an explicit release tag. `@latest` can resolve to a commit from before a package existed if the module has stale pseudo-versions.

Or clone and build:

```sh
git clone https://github.com/hellenicdev/upall.git
cd upall
go build -o upall ./cmd/upall
```

On Windows:

```powershell
git clone https://github.com/hellenicdev/upall.git
cd upall
go build -o upall.exe ./cmd/upall
```

### Cross-compile

```sh
# macOS (Apple Silicon / Intel)
GOOS=darwin GOARCH=arm64 go build -o upall-darwin-arm64 ./cmd/upall
GOOS=darwin GOARCH=amd64 go build -o upall-darwin-amd64 ./cmd/upall

# Linux
GOOS=linux GOARCH=amd64 go build -o upall-linux-amd64 ./cmd/upall
GOOS=linux GOARCH=arm64 go build -o upall-linux-arm64 ./cmd/upall

# Windows
GOOS=windows GOARCH=amd64 go build -o upall-windows-amd64.exe ./cmd/upall
GOOS=windows GOARCH=arm64 go build -o upall-windows-arm64.exe ./cmd/upall
```

## Usage

```sh
upall                      # update everything detected
upall --dry-run            # show what would run, without executing
upall --list               # list detected and known updaters
upall --only brew,npm-global
upall --exclude winget
upall --timeout 30m        # per-updater timeout (default: 20m)
upall --verbose            # print output from successful updaters too
upall --parallel           # run updaters in parallel (experimental)
upall --version
```

### Typical workflow

```sh
# 1) See what upall found on your machine
upall --list

# 2) Preview the exact commands
upall --dry-run

# 3) Run for real
upall
```

## Supported updaters

`upall` only runs an updater when it is detected on the current machine.

| Category | Updaters |
|---|---|
| Windows system | `winget`, `choco`, `scoop`, `wsl --update`, Git for Windows |
| macOS system | Homebrew (`brew`), Mac App Store (`mas`), `softwareupdate -l` (list only) |
| Linux system | `apt`, `dnf`, `yum`, `pacman`, `zypper`, `apk`, `snap`, `flatpak`, firmware metadata via `fwupdmgr` (list only) |
| Cross-platform package/tool managers | Homebrew, `nix-env`, `home-manager`, `asdf`, `mise` |
| JavaScript / Node | `npm -g`, `pnpm -g`, `yarn global`, `bun`, `deno` (standalone installs) |
| Python | `pipx`, `uv tool`, `uv self` (standalone installs) |
| Rust | `rustup`, `cargo-install-update` (when installed) |
| Ruby / .NET / PHP / Go / others | `gem`, `dotnet tool` (global), `composer global`, `juliaup`, `flutter`, `opam`, `conda`, `helm repo update` |
| Dev tools | `gh` extensions, VS Code extensions, `fisher`, `tldr`, `chezmoi`, Neovim `lazy.nvim` plugins |

> The exact command for each updater is visible via `upall --list` and `upall --dry-run`.

## Safety & limitations

This tool is practical, not magical.

- **Not everything is covered.** `upall` updates what it can detect from its built-in updater list. It cannot safely update arbitrary standalone/manual installs (for example a random `.exe` dropped in a folder) because there is no standard source, version, or update channel to trust.
- **Standalone EXEs:** managed executables *are* covered when they were installed via a supported manager (e.g. winget, Scoop, Chocolatey, Homebrew). Unmanaged EXEs are not auto-updated.
- **No "no-breakage" guarantee.** Updates can include breaking changes. `upall` runs the same native update commands you would run yourself; the risk is the same as updating.
- **Review first.** Run `upall --list` and `upall --dry-run` before a real run. Use `--only` / `--exclude` to control scope.
- **Privileges.** Some system updaters need admin/root permissions. On Unix, `upall` uses `sudo` when not root.
- **Guardrails.** macOS `softwareupdate` only lists updates (it does not auto-install or reboot). `fwupdmgr` refreshes/lists firmware updates (it does not auto-install). `deno`/`uv` self-update is skipped when they appear to be package-manager-owned.
- **Scope.** Global package managers/tools only. `upall` does not update project-local dependencies (lockfiles, virtualenvs, `node_modules`, etc.).

## Troubleshooting

### `go install ...@latest` says "does not contain package .../cmd/upall"

You are resolving an older commit. Install an explicit release tag:

```sh
go install github.com/hellenicdev/upall/cmd/upall@v0.1.0
```

### `winget` is marked FAILED even though some apps upgraded

`winget upgrade --all` returns a non-zero exit code when **any** package fails. That is a winget behavior, not an `upall` failure. Run `upall --only winget` and read the output, or fix the individual packages:

```powershell
winget upgrade --id <Package.Id> --force
```

Common causes: a portable package was modified (`--force`), a download timed out, or the package switched install technology (uninstall, then install the new version).

### `pnpm` says the global bin directory is not in PATH

`upall` prepends pnpm's global bin directory for its own run, so `upall --only pnpm-global` works without changes. If you also run `pnpm update -g` yourself, run `pnpm setup` once and open a new terminal.

### `wsl` is detected but WSL is not installed

The `wsl.exe` in `WindowsApps` is a stub that exists even when WSL is missing. Since v0.1.0, `upall` probes `wsl --status` and skips WSL unless it is actually available.

### Running from the current folder on Windows

PowerShell does not run executables from the current directory by name. Use:

```powershell
.\upall.exe
```

## How it works

1. `upall` checks for known tools on `PATH` (and a few common locations).
2. It builds a list of applicable updaters for the current OS.
3. It runs each updater with a timeout, captures output, and prints a summary.
4. Failures in one updater do not stop the others.

There is no background service and no telemetry.

## FAQ

### Does it update absolutely everything installed?

No. It updates the things it can *detect and update safely* through supported package managers/tools. Random manually installed binaries/apps with no known update channel are intentionally not touched.

### Can it update random `.exe` files?

Not by themselves. If the `.exe` was installed through winget/Scoop/Chocolatey, updating that manager covers it. If it was manually dropped somewhere, there is no safe generic way to know how to update it.

### Can updates break things?

Yes. Any update can break things. Use `--dry-run`, `--only`, and `--exclude` to stay in control.

### Does it need config?

No. You can just run `upall`.

## Project layout

```text
cmd/upall/           CLI entrypoint
internal/runner/     command execution helpers
internal/updaters/   updater definitions (system, packages, language tools)
.github/workflows/   CI build matrix
```

## Contributing

Contributions are welcome. Good first additions are:

- new updater definitions (with safe detection and a clear command)
- better detection heuristics for package-manager-owned tools
- tests for updater selection / command construction
- a "report unmanaged executables" mode (scan-only, no auto-replacement)

When adding an updater, keep the rule simple: **detect conservatively, run the native command, never guess ownership.**

## License

[MIT](LICENSE)
