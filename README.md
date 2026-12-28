# upall

`upall` is a cross-platform CLI that updates the package managers and developer tools installed on your machine with one command.

It runs on **Windows, macOS, and Linux** as a single binary.

> **Honest promise:** `upall` updates *what it can detect safely* — not literally every file on your computer. See [Safety & limitations](#safety--limitations).

## Why

Keeping a machine up to date usually means remembering a pile of commands: `winget upgrade --all`, `brew upgrade`, `apt upgrade`, `npm update -g`, `rustup update`, `pipx upgrade-all`, and so on. `upall` detects which of those tools you actually have and runs the right update commands for you.

## Features

- **One command** to update detected system package managers and dev tools
- **Cross-platform**: Windows, macOS, Linux
- **Safe by default**: dry-run mode, explicit target selection, per-updater timeouts, and no firmware/OS auto-install surprises
- **Docker-aware**: pulls newer images used by your containers, and can update opted-in Compose projects end to end
- **Autostart**: one command to run updates automatically at login
- **Friendly output**: clear progress, warnings vs. failures, and actionable hints when something needs manual attention
- **No daemon, no config required**: it inspects your `PATH` and runs native update commands
- **Extensible**: add a new updater in `internal/updaters/`
- **Transparent**: shows the exact command it runs for each updater
- **Experimental `upall executables`**: opt-in updates for a small catalog of stand-alone Windows apps, shipped only in pre-release builds. It can break applications — read the warning below.

## Install

### Prebuilt binaries

Download the archive for your platform from the [Releases](https://github.com/hellenicdev/upall/releases) page, then put the `upall` binary on your `PATH`. Every release ships with checksums and build provenance — see [Releases & signing](#releases--signing).

### Build from source (Go 1.22+)

```sh
go install github.com/hellenicdev/upall/cmd/upall@v0.1.4
```

> Use an explicit release tag (replace with the latest release). `@latest` can resolve to a stale pseudo-version on this module.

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
upall --full-output        # print full, untruncated output from every updater
upall --strict             # treat warnings as failures (for CI)
upall --parallel           # run updaters in parallel (experimental)
upall --version

upall autostart install    # run upall automatically at login
upall autostart status
upall autostart uninstall

# Pre-release builds only (see "Experimental" below)
upall executables --check  # report updates for stand-alone Windows apps
upall executables          # scan, then prompt before installing
```

> `upall executables` is **not present in stable releases**. Stable binaries print an explanation and exit with code 2.

### Typical workflow

```sh
# 1) See what upall found on your machine
upall --list

# 2) Preview the exact commands
upall --dry-run

# 3) Run for real
upall
```

## Run automatically at login

`upall autostart install` registers a **per-user** login entry. No system-wide service and no admin rights are required, so the entry belongs to your account and is easy to remove.

```sh
upall autostart install                        # every detected updater at login
upall autostart install -- --exclude winget    # narrower set (anything after --)
upall autostart status                         # is it installed, and where?
upall autostart uninstall                      # remove it
```

| OS | Mechanism | Notes |
|---|---|---|
| Windows | Task Scheduler logon trigger, 2-minute delay | Falls back to the `HKCU\...\Run` key if Task Scheduler creation is denied |
| macOS | launchd LaunchAgent in `~/Library/LaunchAgents` | Output is appended to `~/Library/Logs/upall-autostart.log` |
| Linux | systemd user service | Falls back to an XDG `.desktop` autostart entry when no systemd user manager is available (e.g. WSL, minimal containers) |

`upall autostart status` prints the backend it found, and exits non-zero when autostart is not installed, which makes it usable in scripts.

Autostart runs as **you**, without elevation. Updaters that need root/admin may prompt for credentials or fail with a permission warning; use `--exclude` if you want to keep the unattended run limited to user-scoped tools:

```sh
upall autostart install -- --exclude apt,dnf,snap,winget
```

Logs:

- Windows: Task Scheduler → *Task Scheduler Library* → `upall-autostart` → **History**
- macOS: `tail -f ~/Library/Logs/upall-autostart.log`
- Linux (systemd): `journalctl --user -u upall-autostart.service`

## Docker containers

Containers are immutable, so there is no generic "patch a running container" operation. `upall` does the safe part automatically and leaves the disruptive part to you:

- **`docker-images`** (on by default when Docker is running) pulls the newest version of every pullable image used by a container. It **does not restart or recreate anything**. If a container is still on the old image, the output lists it and tells you to recreate it.
- **`docker-compose`** (opt-in) runs `docker compose pull` followed by `docker compose up -d --no-build` for the projects you explicitly list. This *does* recreate containers, so it is marked as a risk in `--list`.

`upall` never scans your disk for Compose files. Point it at the projects you want updated:

```sh
# macOS / Linux
export UPALL_COMPOSE_DIRS="$HOME/projects/web,$HOME/projects/api"

# Windows PowerShell
$env:UPALL_COMPOSE_DIRS = "$HOME\projects\web;$HOME\projects\api"
```

Or name the files explicitly (comma- or semicolon-separated):

```sh
export UPALL_COMPOSE_FILES="/srv/app/compose.yaml,/srv/api/docker-compose.yml"
```

Preview what would happen first:

```sh
upall --only docker-compose --dry-run
upall --only docker-compose
```

> Compose updates assume the project already exists. `upall` does not create new containers, prune images, or touch volumes. `docker compose up -d` can restart services briefly.

## Experimental: stand-alone Windows apps (`upall executables`)

> **EXPERIMENTAL — NOT STABLE.** `upall executables` downloads and runs third-party installers. It can break, corrupt, or downgrade applications, lose settings, or fail halfway. There is no automatic rollback. Do not run it unattended. Back up important data first.
>
> This command ships **only in pre-release builds** (for example `v0.2.0-alpha.1`), never in a stable release. Its catalog format and flags may change between pre-releases. Report breakage at [github.com/hellenicdev/upall/issues](https://github.com/hellenicdev/upall/issues).

Plain `upall` updates tools that were installed through a package manager. `upall executables` is an opt-in experiment for a **small, fixed catalog** of GUI applications that update themselves with a normal installer. It never guesses: an app is only touched if its uninstall entry matches a catalog rule.

### Install a pre-release build

Download the archive for your platform from the [Releases](https://github.com/hellenicdev/upall/releases) page and pick a tag containing a hyphen, such as `v0.2.0-alpha.1`. Builds from those tags are compiled with the `experimental` build tag and published as GitHub pre-releases.

To build it yourself:

```sh
go build -tags experimental -o upall ./cmd/upall
```

A build **without** `-tags experimental` contains only a stub. Running `upall executables` there prints a message and exits with code 2.

### Usage

```sh
upall executables                       # scan, then prompt before installing
upall executables --check               # report only; exit 2 if updates exist
upall executables --dry-run             # alias for --check
upall executables --apply               # apply, still asks for confirmation
upall executables --apply --yes         # no prompt (required when non-interactive)
upall executables --only audacity,obs-studio
upall executables --exclude vlc
upall executables --include-beta        # allow prerelease vendor versions
upall executables --catalog             # show the built-in app catalog
upall executables --include-unknown     # also list uncataloged installed apps
upall executables --timeout 30m         # per-app download/install timeout
upall executables --allow-unsigned audacity   # accept an unsigned installer for one app
```

Exit codes:

| Code | Meaning |
|---|---|
| `0` | Nothing to do, or the requested action completed without failures |
| `1` | An error occurred (or a warning with `--strict`) |
| `2` | `--check` found updates, or the command was used incorrectly |

When stdin is not a terminal, the default mode and `--apply` without `--yes` refuse to change anything. Machine-wide installs require an elevated terminal; `upall` never triggers UAC or `sudo` on its own.

### Which apps are covered

The catalog is embedded in the binary. Each entry uses one of three backends:

| App ID | Application | Backend |
|---|---|---|
| `audacity` | Audacity | Direct GitHub release (MSI) |
| `notepad-plus-plus` | Notepad++ | Direct GitHub release (NSIS) |
| `obs-studio` | OBS Studio | Direct GitHub release (NSIS) |
| `orca-slicer` | OrcaSlicer | winget (`SoftFever.OrcaSlicer`) |
| `7zip` | 7-Zip | winget (`7zip.7zip`) |
| `vlc` | VLC media player | winget (`VideoLAN.VLC`) |
| `gimp` | GIMP | winget (`GIMP.GIMP`) |
| `blender` | Blender | winget (`BlenderFoundation.Blender`) |
| `sharex` | ShareX | winget (`ShareX.ShareX`) |
| `dbeaver` | DBeaver Community | winget (`DBeaver.DBeaver.Community`) |
| `github-desktop` | GitHub Desktop | Detection only (self-updater) |
| `android-studio` | Android Studio | Detection only (self-updater) |

- **Direct** entries fetch the newest stable GitHub release, choose the vendor installer for your architecture, verify its published SHA-256 digest, verify its Authenticode signature and publisher, then run it silently.
- **winget** entries delegate to `winget upgrade --id ... --exact --silent`, so the winget manifest supplies hashes and silent switches.
- **Self-updater** entries are reported but never modified. GitHub Desktop and Android Studio update themselves.

### Safety rules

- **Catalog only.** No disk scanning and no arbitrary `.exe` support. Discovery reads only the standard per-user and machine-wide uninstall registry keys.
- **No downgrades.** If the installed version is newer than the newest release, it is skipped.
- **No silent trust bypass.** Installers are hash-checked when a digest exists. Direct entries also require a valid Authenticode signature from the expected publisher. `--allow-unsigned <id>` is a per-app, explicit override.
- **No upgrades are silent about risk.** Major-version jumps are flagged, as is a change in installer technology (for example an old Inno Setup install being replaced by an MSI). Those warnings do not block the update; read them before applying.
- **Running apps are skipped.** Close the app and run the command again.
- **Managed apps are skipped.** If an app was installed by winget, Scoop, Chocolatey, Steam, the Microsoft Store, or another launcher, `upall executables` reports the owner and leaves it alone.
- **No rollback.** Installers are kept under the user cache directory for inspection, but a failed or unwanted update must be repaired manually.
- **Autostart never includes it.** `upall autostart` runs plain `upall`; it cannot invoke `executables`.
- **Windows only for now.** macOS and Linux are not supported in this first experiment.

Set `UPALL_GITHUB_TOKEN` (or `GH_TOKEN`) to raise the GitHub API rate limit used for direct entries. Release metadata is cached for six hours, and cached data is used when GitHub is unreachable.

## Releases & signing

Every tagged release is built by GitHub Actions for six targets:

`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`, `windows/arm64`.

Each release includes the archives, a `checksums.txt`, and a Sigstore bundle.

### What is signed, and by whom

There are two separate trust layers, and it helps to know which one you are checking:

| Layer | What it proves | Cost |
|---|---|---|
| **Sigstore + GitHub attestations** | The archive was built by this repository's release workflow, from this commit, and has not been altered. | Free |
| **Authenticode / Apple Developer ID** | Windows SmartScreen and macOS Gatekeeper recognize a verified publisher. | Paid certificates |

Sigstore and attestations are always on. OS-native publisher signing is wired in but only runs when the corresponding repository secrets are configured (see [`.github/workflows/release.yml`](.github/workflows/release.yml)).

> Signed is not the same as harmless. A signature proves *who built it and that it is unmodified*; it does not guarantee the tool cannot break a machine. Antivirus heuristics can still flag any unsigned Go binary.

### Verify a download

Verify the checksum and the build provenance:

```sh
sha256sum -c checksums.txt

gh attestation verify upall_v0.1.4_linux_amd64.tar.gz \
  --repo hellenicdev/upall
```

Verify the Sigstore signature on the checksum file (requires [cosign](https://docs.sigstore.dev/cosign/installation/)):

```sh
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/hellenicdev/upall/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
```

On Windows, use `Get-FileHash .\upall_v0.1.4_windows_amd64.zip -Algorithm SHA256` and compare it with `checksums.txt`.

### Enabling publisher signing

Set these repository secrets (**Settings → Secrets and variables → Actions**), then push a new tag:

| Secret | Purpose |
|---|---|
| `WINDOWS_CERT_PFX_BASE64` | Base64 of your Authenticode `.pfx` |
| `WINDOWS_CERT_PASSWORD` | Password for the `.pfx` |
| `MACOS_CERT_P12_BASE64` | Base64 of your Developer ID Application `.p12` |
| `MACOS_CERT_PASSWORD` | Password for the `.p12` |
| `APPLE_ID` | Apple ID used for notarization |
| `APPLE_TEAM_ID` | Apple Developer team ID |
| `APPLE_APP_PASSWORD` | App-specific password for notarization |

Generate the base64 values without a trailing newline:

```sh
# macOS / Linux
base64 -w0 cert.pfx > cert.pfx.b64
base64 -w0 cert.p12 > cert.p12.b64
```

```powershell
# Windows
[Convert]::ToBase64String([IO.File]::ReadAllBytes("cert.pfx")) | Set-Content -NoNewline cert.pfx.b64
```

## Supported updaters

`upall` only runs an updater when it is detected on the current machine.

| Category | Updaters |
|---|---|
| Windows system | `winget` (incl. unknown versions), `choco`, `scoop`, `wsl --update` (only when WSL is installed), Git for Windows |
| macOS system | Homebrew (`brew` formulae+casks), Mac App Store (`mas`), `softwareupdate -l` (list only) |
| Linux system | `apt`, `dnf`, `yum`, `pacman`, `zypper`, `apk`, `snap`, `flatpak`, firmware metadata via `fwupdmgr` (list only) |
| Cross-platform package/tool managers | Homebrew, `nix-env`, `home-manager`, `asdf`, `mise` |
| JavaScript / Node | `npm -g`, `pnpm -g`, `yarn global` (classic Yarn), `bun`, `deno` (standalone installs) |
| Python | `pipx`, `uv tool`, `uv self` (standalone installs), outdated user-site `pip` packages (list only) |
| Rust | `rustup`, `cargo-install-update` (when installed) |
| Ruby / .NET / PHP / others | `gem`, `dotnet tool` (global), `composer global`, `juliaup`, `flutter`, `opam`, `conda`, `helm repo update` |
| Docker | `docker-images` (pull images used by containers, no restart), `docker-compose` (opt-in pull + recreate from `UPALL_COMPOSE_DIRS` / `UPALL_COMPOSE_FILES`) |
| Dev tools | `gh` extensions, VS Code / VS Code Insiders extensions, `fisher`, `tldr`, `chezmoi`, Neovim `lazy.nvim` plugins |

> The exact command for each updater is visible via `upall --list` and `upall --dry-run`.

## Safety & limitations

This tool is practical, not magical.

- **Not everything is covered.** `upall` updates what it can detect from its built-in updater list. It cannot safely update arbitrary standalone/manual installs (for example a random `.exe` dropped in a folder) because there is no standard source, version, or update channel to trust.
- **Standalone EXEs:** managed executables *are* covered when they were installed via a supported manager (e.g. winget, Scoop, Chocolatey, Homebrew). Unmanaged EXEs are not auto-updated. The experimental [`upall executables`](#experimental-stand-alone-windows-apps-upall-executables) command covers a small fixed catalog of Windows GUI apps in pre-release builds; it is intentionally not part of stable releases.
- **No "no-breakage" guarantee.** Updates can include breaking changes. `upall` runs the same native update commands you would run yourself; the risk is the same as updating.
- **Review first.** Run `upall --list` and `upall --dry-run` before a real run. Use `--only` / `--exclude` to control scope.
- **Privileges.** Some system updaters need admin/root permissions. On Unix, `upall` uses `sudo` when not root.
- **Guardrails.** macOS `softwareupdate` only lists updates (it does not auto-install or reboot). `fwupdmgr` refreshes/lists firmware updates (it does not auto-install). `deno`/`uv` self-update is skipped when they appear to be package-manager-owned.
- **Docker is pull-only by default.** `docker-images` never restarts or recreates containers. Compose projects are updated only when you opt in with `UPALL_COMPOSE_DIRS`/`UPALL_COMPOSE_FILES`, and `docker compose up -d` can briefly restart services. Images, containers, volumes, and build caches are never pruned.
- **Autostart is per-user.** `upall autostart install` creates a login entry for your account; it does not create a system service or grant elevation. Updaters that need root/admin may prompt or warn during an unattended run.
- **Scope.** Global package managers/tools only. `upall` does not update project-local dependencies (lockfiles, virtualenvs, `node_modules`, etc.).

## Troubleshooting

### `go install ...@latest` says "does not contain package .../cmd/upall"

You are resolving an older commit. Install an explicit release tag:

```sh
go install github.com/hellenicdev/upall/cmd/upall@v0.1.4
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

### Docker updaters are not detected

`upall` only enables Docker updaters when the daemon answers (`docker info`). Start Docker Desktop or the Docker service and re-run `upall --list`. If Docker is running:

- `docker-images` is detected automatically.
- `docker-compose` additionally needs at least one entry in `UPALL_COMPOSE_DIRS` or `UPALL_COMPOSE_FILES`, plus Docker Compose v2 (`docker compose`) or standalone `docker-compose`.

### Autostart installed, but nothing seems to run

- The entry runs at **login**, not at boot, and as your user without elevation.
- Windows: Task Scheduler runs it 2 minutes after you sign in. Check the task's **History** tab.
- macOS: check `~/Library/Logs/upall-autostart.log`.
- Linux (systemd): `systemctl --user status upall-autostart.service` and `journalctl --user -u upall-autostart.service`.
- If the binary was moved or deleted, reinstall the entry: `upall autostart uninstall && upall autostart install`.

`upall autostart install` refuses to pin a binary inside a temporary build directory. Install `upall` somewhere stable first.

### `upall autostart install` fails

On Windows it first tries Task Scheduler and falls back to the current-user `Run` key automatically. If both fail, the account is heavily restricted; use Task Scheduler manually with an "At log on" trigger pointing at the `upall` binary.

On Linux, if no systemd user manager is available, `upall` writes an XDG autostart entry instead. Entries in `~/.config/autostart` only run when a desktop session starts.

### `upall executables` says it is not included in stable builds

That is intentional. The command exists only in pre-release builds compiled with `-tags experimental`. Download a tag such as `v0.2.0-alpha.1` from [Releases](https://github.com/hellenicdev/upall/releases), or build it with `go build -tags experimental -o upall ./cmd/upall`.

### `upall executables` skips an app because administrator privileges are required

The app is installed for all users (usually under `C:\Program Files`). Open an elevated terminal and run the command again. `upall` will not raise a UAC prompt on its own.

### `upall executables` refuses an installer because its signature is not valid

The downloaded file did not carry a valid Authenticode signature from the expected publisher, so it was not run. This can also happen if the certificate chain cannot be checked offline. Do not bypass this casually; if you have independently verified the file, `--allow-unsigned <app-id>` accepts the risk for that one app. The SHA-256 digest check still applies.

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

Not by themselves. If the `.exe` was installed through winget/Scoop/Chocolatey, updating that manager covers it. If it was manually dropped somewhere, there is no safe generic way to know how to update it. Pre-release builds add `upall executables`, which covers a small fixed catalog of known Windows GUI apps; it never touches arbitrary files.

### Can updates break things?

Yes. Any update can break things. Use `--dry-run`, `--only`, and `--exclude` to stay in control.

### Does it update Docker containers?

It pulls newer images for the containers you already have, and reports which containers are still running an older image. It deliberately does **not** recreate running containers by default. For Compose projects you explicitly list, `docker-compose` can pull and recreate them in one step.

### Can it run on a schedule or at startup?

Yes, at login: `upall autostart install`. For anything more specific, use your OS scheduler (Task Scheduler, launchd, or a systemd user timer) and call `upall` directly.

### Does it need config?

No. You can just run `upall`. Docker Compose projects are the one opt-in feature, because guessing which projects to restart would be unsafe.

## Project layout

```text
cmd/upall/           CLI entrypoint
internal/runner/     command execution helpers
internal/updaters/   updater definitions (system, packages, language tools, Docker)
internal/autostart/  per-user login entries (Task Scheduler, launchd, systemd/XDG)
.github/workflows/   CI build matrix and signed release pipeline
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
