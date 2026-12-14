package updaters

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// languageUpdaters covers language toolchains and language-specific package managers.
func languageUpdaters() []Updater {
	return []Updater{
		{
			Name:        "rustup",
			Description: "Rust toolchains (rustup)",
			Detect:      func() bool { return has("rustup") },
			Command:     "rustup update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "rustup", "update")
			},
		},
		{
			Name:        "cargo-install-update",
			Description: "Cargo-installed binaries (cargo-install-update)",
			Detect:      func() bool { return has("cargo") && has("cargo-install-update") },
			Command:     "cargo install-update -a",
			Run: func(ctx context.Context) (string, error) {
				// `cargo install-update -a` updates all cargo-installed binaries.
				return runCmd(ctx, "cargo", "install-update", "-a")
			},
		},
		{
			Name:        "npm-global",
			Description: "Global npm packages",
			Detect:      func() bool { return has("npm") },
			Command:     "npm update -g",
			Run: func(ctx context.Context) (string, error) {
				prefix, _ := npmGlobalPrefix()

				// If upall was started as root via sudo, keep system prefixes as root
				// but run user-owned prefixes as the original user to avoid creating
				// root-owned files in their home directory.
				if user := invokingUser(); user != "" && runtime.GOOS != "windows" {
					if npmPrefixOwnedByUser(prefix) {
						return runAsInvokingUser(ctx, "npm", "update", "-g")
					}
					return runCmd(ctx, "npm", "update", "-g")
				}

				out, err := runCmd(ctx, "npm", "update", "-g")
				if err == nil {
					return out, nil
				}
				if !isNpmPermissionError(out, err) {
					return out, err
				}
				// System/root-owned prefix: retry with non-interactive sudo.
				// This fixes the common case where Node was installed via apt/system
				// packages and global npm modules live under /usr.
				// We use sudo -n because upall captures command output (no TTY for a
				// password prompt). If passwordless sudo is unavailable, fall through
				// to the actionable warning.
				if runtime.GOOS != "windows" && !isRoot() && npmPrefixNeedsPrivilege(prefix) && has("sudo") {
					sudoOut, sudoErr := runCmd(ctx, "sudo", "-n", "npm", "update", "-g")
					combined := out
					if strings.TrimSpace(sudoOut) != "" {
						if combined != "" {
							combined += "\n"
						}
						combined += "$ sudo -n npm update -g\n" + sudoOut
					}
					if sudoErr == nil {
						return combined, nil
					}
					// If sudo couldn't run non-interactively, keep the original error
					// context so the warning tells the user what to do manually.
					out = combined
					err = sudoErr
				}
				return out, err
			},
		},
		{
			Name:        "pnpm-global",
			Description: "Global pnpm packages",
			Detect:      func() bool { return has("pnpm") },
			Command:     "pnpm update -g",
			Run: func(ctx context.Context) (string, error) {
				env := pnpmEnv(ctx)
				// pnpm v9+ uses `pnpm update -g`; older versions use `pnpm -g update`.
				// If upall is running as root via sudo, run pnpm as the original user:
				// pnpm manages user-home global packages and refuses to run under sudo.
				out, err := runAsInvokingUserEnv(ctx, env, "pnpm", "update", "-g")
				if err != nil && (strings.Contains(out, "Unknown") || strings.Contains(strings.ToLower(out), "unknown option")) {
					return runAsInvokingUserEnv(ctx, env, "pnpm", "-g", "update")
				}
				return out, err
			},
		},
		{
			Name:        "yarn-global",
			Description: "Global Yarn packages (classic Yarn)",
			Detect:      func() bool { return has("yarn") && yarnIsClassic() },
			Command:     "yarn global upgrade",
			Run: func(ctx context.Context) (string, error) {
				// User-scoped: when upall was started with sudo, keep yarn operating
				// on the invoking user's home/config.
				out, err := runAsInvokingUser(ctx, "yarn", "global", "upgrade")
				return out, err
			},
		},
		{
			Name:        "bun",
			Description: "Bun runtime",
			Detect:      func() bool { return has("bun") },
			Command:     "bun upgrade",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "bun", "upgrade")
			},
		},
		{
			Name:        "pipx",
			Description: "pipx-installed Python apps",
			Detect:      func() bool { return has("pipx") },
			Command:     "pipx upgrade-all",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "pipx", "upgrade-all")
			},
		},
		{
			Name:        "uv-tool",
			Description: "uv-installed Python tools",
			Detect:      func() bool { return has("uv") },
			Command:     "uv tool upgrade --all",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "uv", "tool", "upgrade", "--all")
			},
		},
		{
			Name:        "pip3-user",
			Description: "Outdated user-site Python packages (lists only; no auto-upgrade)",
			Risk:        "manual",
			Detect:      func() bool { return has("python") || has("python3") },
			Command:     "python -m pip list --user --outdated",
			Run: func(ctx context.Context) (string, error) {
				name := "python"
				if !has("python") && has("python3") {
					name = "python3"
				}
				out, err := runCmd(ctx, name, "-m", "pip", "list", "--user", "--outdated", "--format=columns")
				if err != nil {
					// Some environments have no user-site packages or pip unavailable.
					if strings.Contains(strings.ToLower(out+err.Error()), "no module named pip") {
						return "pip is not installed for this Python interpreter", nil
					}
					return out, err
				}
				if strings.TrimSpace(out) == "" || !strings.Contains(out, "\n") {
					return "No outdated user-site pip packages.", nil
				}
				return out + "\n\n(list only; upgrade individual packages manually with: python -m pip install --user --upgrade <pkg>)", nil
			},
		},
		{
			Name: "pip-user",
			Detect: func() bool {
				// Only run when pip is present and not managed by a system policy that blocks it.
				// We attempt only if explicitly safe-ish; skip to avoid breaking system python.
				// Enable via --all/--include-risky in the future; for now detect but be conservative.
				return false && has("pip")
			},
			Command: "pip install --upgrade --user (pip packages)",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "pip", "list", "--outdated", "--user")
			},
		},
		{
			Name:        "gem",
			Description: "RubyGems and installed gems",
			Detect:      func() bool { return has("gem") },
			Command:     "gem update --system && gem update",
			Run: func(ctx context.Context) (string, error) {
				// gem update --system may need privileges on system rubies; keep going on failure.
				var combined string
				out1, err1 := runCmd(ctx, "gem", "update", "--system")
				if out1 != "" {
					combined = out1
				}
				if err1 != nil {
					if combined != "" {
						combined += "\n"
					}
					combined += "(gem update --system: " + err1.Error() + ")"
				}
				out2, err2 := runCmd(ctx, "gem", "update")
				if out2 != "" {
					if combined != "" {
						combined += "\n"
					}
					combined += out2
				}
				// If system update failed but gem update succeeded, report success.
				if err2 == nil {
					return combined, nil
				}
				return combined, err2
			},
		},
		{
			Name:        "dotnet-tool",
			Description: "Global .NET tools",
			Detect:      func() bool { return has("dotnet") },
			Command:     "dotnet tool list -g (then update each)",
			Run: func(ctx context.Context) (string, error) {
				listOut, err := runCmd(ctx, "dotnet", "tool", "list", "-g")
				if err != nil {
					return listOut, err
				}
				tools := parseDotnetToolList(listOut)
				if len(tools) == 0 {
					if listOut != "" {
						return listOut + "\n(no global dotnet tools to update)", nil
					}
					return "no global dotnet tools to update", nil
				}
				combined := listOut
				var firstErr error
				for _, t := range tools {
					out, e := runCmd(ctx, "dotnet", "tool", "update", "-g", t)
					combined += "\n$ dotnet tool update -g " + t + "\n" + out
					if e != nil && firstErr == nil {
						firstErr = e
					}
				}
				return combined, firstErr
			},
		},
		{
			Name:        "gh-extensions",
			Description: "GitHub CLI extensions",
			Detect:      func() bool { return has("gh") },
			Command:     "gh extension upgrade --all",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "gh", "extension", "upgrade", "--all")
			},
		},
		{
			Name:        "deno",
			Description: "Deno runtime (standalone installs only)",
			Detect:      func() bool { return has("deno") && denoIsStandalone() },
			Command:     "deno upgrade",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "deno", "upgrade")
			},
		},
		{
			Name:        "composer-global",
			Description: "Global Composer packages",
			Detect:      func() bool { return has("composer") },
			Command:     "composer global update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "composer", "global", "update")
			},
		},
		{
			Name:    "go-tools",
			Detect:  func() bool { return false && has("go") },
			Command: "go install tool updates (manual/opt-in)",
			Run: func(ctx context.Context) (string, error) {
				return "skipped: updating arbitrary go-installed binaries is not safe automatically", nil
			},
		},
		{
			Name: "sdkman",
			Detect: func() bool {
				return has("bash") && fileExists(expandHome("~/.sdkman/bin/sdkman-init.sh")) && runtime.GOOS != "windows"
			},
			Command: "sdk selfupdate && sdk upgrade",
			Run: func(ctx context.Context) (string, error) {
				// sdk is a shell function; source init script.
				cmd := "source \"$HOME/.sdkman/bin/sdkman-init.sh\" && sdk selfupdate && sdk upgrade"
				return shellCmd(ctx, cmd)
			},
		},
		{
			Name:    "juliaup",
			Detect:  func() bool { return has("juliaup") },
			Command: "juliaup update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "juliaup", "update")
			},
		},
		{
			Name:    "flutter",
			Detect:  func() bool { return has("flutter") },
			Command: "flutter upgrade",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "flutter", "upgrade")
			},
		},
		{
			Name:    "opam",
			Detect:  func() bool { return has("opam") },
			Command: "opam update && opam upgrade -y",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runCmd(ctx, "opam", "update")
				combined := out1
				if err != nil {
					return combined, err
				}
				out2, err := runCmd(ctx, "opam", "upgrade", "-y")
				if out2 != "" {
					if combined != "" {
						combined += "\n"
					}
					combined += out2
				}
				return combined, err
			},
		},
		{
			Name:    "conda",
			Detect:  func() bool { return has("conda") },
			Command: "conda update -y --all (base)",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "conda", "update", "-y", "--all")
			},
		},
		{
			Name:    "helm-repos",
			Detect:  func() bool { return has("helm") },
			Command: "helm repo update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "helm", "repo", "update")
			},
		},
	}
}

func pnpmGlobalBin(ctx context.Context) string {
	if out, err := runCmd(ctx, "pnpm", "bin", "-g"); err == nil {
		if dir := firstLine(out); dir != "" {
			return dir
		}
	}
	if out, err := runCmd(ctx, "pnpm", "config", "get", "global-bin-dir"); err == nil {
		if dir := firstLine(out); dir != "" && !strings.EqualFold(dir, "undefined") {
			return dir
		}
	}
	return ""
}

// pnpmEnv builds the environment for pnpm global operations. Newer pnpm
// versions require PNPM_HOME to be set and present on PATH.
func npmGlobalPrefix() (string, error) {
	out, err := quickOut("npm", "config", "get", "prefix")
	if err != nil {
		return "", err
	}
	prefix := firstLine(out)
	if prefix == "" || strings.EqualFold(prefix, "undefined") || strings.EqualFold(prefix, "null") {
		return "", os.ErrNotExist
	}
	return prefix, nil
}

func npmPrefixOwnedByUser(prefix string) bool {
	user := invokingUser()
	if user == "" || prefix == "" {
		return false
	}
	clean := filepath.Clean(prefix)
	for _, sys := range []string{"/usr", "/usr/local", "/lib", "/lib64", "/snap"} {
		if clean == sys || strings.HasPrefix(clean, sys+"/") {
			return false
		}
	}
	for _, homeBase := range []string{"/home/" + user, "/Users/" + user, "/root"} {
		if clean == homeBase || strings.HasPrefix(clean, homeBase+"/") {
			return homeBase != "/root"
		}
	}
	// Unknown non-system path under /home is treated as user-owned.
	if strings.HasPrefix(clean, "/home/") {
		return true
	}
	return false
}

func npmPrefixNeedsPrivilege(prefix string) bool {
	if runtime.GOOS == "windows" || prefix == "" {
		return false
	}
	clean := filepath.Clean(prefix)
	if clean == "/usr" || clean == "/usr/local" || strings.HasPrefix(clean, "/usr/") {
		return !pathWritable(clean)
	}
	return !pathWritable(clean)
}

func pathWritable(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil {
		// Fall back to nearest existing parent.
		parent := filepath.Dir(dir)
		for parent != dir {
			if pinfo, perr := os.Stat(parent); perr == nil {
				info = pinfo
				dir = parent
				break
			}
			dir = parent
			parent = filepath.Dir(parent)
		}
		if info == nil {
			return false
		}
	}
	if !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	f, err := os.CreateTemp(dir, ".upall-write-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return true
}

func isNpmPermissionError(out string, err error) bool {
	lower := strings.ToLower(out + "\n" + err.Error())
	return strings.Contains(lower, "eacces") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "access is denied")
}

func pnpmEnv(ctx context.Context) map[string]string {
	env := map[string]string{}
	binDir := pnpmGlobalBin(ctx)
	if binDir == "" {
		// Fall back to the standard default location.
		if runtime.GOOS == "windows" {
			binDir = filepath.Join(os.Getenv("LocalAppData"), "pnpm")
		} else {
			binDir = filepath.Join(home(), ".local", "share", "pnpm")
		}
	}
	if binDir != "" {
		env["PNPM_HOME"] = binDir
		env["PATH"] = prependPath(binDir)
	}
	return env
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func parseDotnetToolList(out string) []string {
	var tools []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(strings.ToLower(line), "package ") || strings.HasPrefix(line, "-") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// Skip header-ish lines.
		lower := strings.ToLower(fields[0])
		if lower == "package" || lower == "id" {
			continue
		}
		tools = append(tools, fields[0])
	}
	return tools
}

func denoIsStandalone() bool {
	lp, err := lookPath("deno")
	if err != nil {
		return true
	}
	lower := strings.ToLower(filepath.ToSlash(lp))
	if strings.Contains(lower, "/homebrew/") || strings.Contains(lower, "cellar/") ||
		strings.Contains(lower, "/.cargo/bin/") || strings.Contains(lower, "\\scoop\\") ||
		strings.Contains(lower, "chocolatey") {
		return false
	}
	return true
}

func yarnIsClassic() bool {
	out, err := quickOut("yarn", "--version")
	if err != nil {
		return false
	}
	v := strings.TrimSpace(out)
	return strings.HasPrefix(v, "1.")
}
