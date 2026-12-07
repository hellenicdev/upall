package updaters

import (
	"context"
	"os"
	"runtime"
	"strings"
)

// systemUpdaters covers OS-level package managers.
func systemUpdaters() []Updater {
	return []Updater{
		{
			Name:        "winget",
			Description: "Windows Package Manager apps",
			Detect:      func() bool { return isOS("windows") && has("winget") },
			Command:     "winget upgrade --all --silent --accept-package-agreements --accept-source-agreements --disable-interactivity --include-unknown",
			Run: func(ctx context.Context) (string, error) {
				out, err := runCmd(ctx, "winget", "upgrade", "--all", "--silent",
					"--accept-package-agreements", "--accept-source-agreements",
					"--disable-interactivity", "--include-unknown")
				if err == nil {
					return out, nil
				}
				lower := strings.ToLower(out)
				// winget returns non-zero when some packages failed but others may
				// have upgraded. Treat "partially succeeded" as a warning, not a hard
				// failure that hides the real per-package issues.
				if strings.Contains(lower, "upgrades available") ||
					strings.Contains(lower, "installed") ||
					strings.Contains(lower, "package(s) have version numbers") ||
					strings.Contains(lower, "installer failed") ||
					strings.Contains(lower, "upgrade blocked") {
					return out, &partialError{err: err, output: out}
				}
				return out, err
			},
		},
		{
			Name:        "choco",
			Description: "Chocolatey packages",
			Detect:      func() bool { return isOS("windows") && has("choco") },
			Command:     "choco upgrade all -y",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "choco", "upgrade", "all", "-y")
			},
		},
		{
			Name:        "scoop",
			Description: "Scoop apps and buckets",
			Detect:      func() bool { return isOS("windows") && has("scoop") },
			Command:     "scoop update; scoop update *",
			Run: func(ctx context.Context) (string, error) {
				// Update scoop itself and its buckets first, then apps.
				out1, err1 := runCmd(ctx, "scoop", "update")
				out2, err2 := runCmd(ctx, "scoop", "update", "*")
				out := out1
				if out2 != "" {
					if out != "" {
						out += "\n"
					}
					out += out2
				}
				if err1 != nil {
					return out, err1
				}
				return out, err2
			},
		},
		{
			Name:        "brew",
			Description: "Homebrew formulae and casks",
			Detect:      func() bool { return (isOS("darwin", "linux")) && has("brew") },
			Command:     "brew update && brew upgrade && brew cleanup",
			Run: func(ctx context.Context) (string, error) {
				// Run as separate steps so partial progress is visible.
				var combined string
				steps := [][]string{
					{"update"},
					{"upgrade"},
					{"upgrade", "--cask"},
					{"cleanup"},
				}
				for _, args := range steps {
					out, err := runCmd(ctx, "brew", args...)
					if out != "" {
						if combined != "" {
							combined += "\n"
						}
						combined += "$ brew " + join(args) + "\n" + out
					}
					// brew upgrade --cask can fail if no casks; don't hard-fail on it.
					if err != nil && !(len(args) > 0 && args[0] == "upgrade" && len(args) > 1 && args[1] == "--cask") {
						// also tolerate "cleanup" non-fatal? no, report it.
						if len(args) > 0 && args[0] == "cleanup" {
							// cleanup errors are non-critical
							combined += "\n(cleanup warning: " + err.Error() + ")"
							continue
						}
						return combined, err
					}
				}
				return combined, nil
			},
		},
		{
			Name:    "apt",
			Detect:  func() bool { return isOS("linux") && has("apt-get") },
			Command: "sudo apt-get update && sudo apt-get upgrade -y",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runPrivileged(ctx, "apt-get", "update")
				combined := out1
				if err != nil {
					return combined, err
				}
				out2, err := runPrivileged(ctx, "apt-get", "upgrade", "-y")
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
			Name:    "dnf",
			Detect:  func() bool { return isOS("linux") && has("dnf") },
			Command: "sudo dnf upgrade -y",
			Run: func(ctx context.Context) (string, error) {
				return runPrivileged(ctx, "dnf", "upgrade", "-y")
			},
		},
		{
			Name:    "yum",
			Detect:  func() bool { return isOS("linux") && has("yum") && !has("dnf") },
			Command: "sudo yum update -y",
			Run: func(ctx context.Context) (string, error) {
				return runPrivileged(ctx, "yum", "update", "-y")
			},
		},
		{
			Name:    "pacman",
			Detect:  func() bool { return isOS("linux") && has("pacman") },
			Command: "sudo pacman -Syu --noconfirm",
			Run: func(ctx context.Context) (string, error) {
				return runPrivileged(ctx, "pacman", "-Syu", "--noconfirm")
			},
		},
		{
			Name:    "zypper",
			Detect:  func() bool { return isOS("linux") && has("zypper") },
			Command: "sudo zypper refresh && sudo zypper update -y",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runPrivileged(ctx, "zypper", "refresh")
				combined := out1
				if err != nil {
					return combined, err
				}
				out2, err := runPrivileged(ctx, "zypper", "update", "-y")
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
			Name:    "apk",
			Detect:  func() bool { return isOS("linux") && has("apk") },
			Command: "sudo apk update && sudo apk upgrade",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runPrivileged(ctx, "apk", "update")
				combined := out1
				if err != nil {
					return combined, err
				}
				out2, err := runPrivileged(ctx, "apk", "upgrade")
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
			Name:    "snap",
			Detect:  func() bool { return isOS("linux") && has("snap") },
			Command: "sudo snap refresh",
			Run: func(ctx context.Context) (string, error) {
				return runPrivileged(ctx, "snap", "refresh")
			},
		},
		{
			Name:    "flatpak",
			Detect:  func() bool { return isOS("linux") && has("flatpak") },
			Command: "flatpak update -y",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "flatpak", "update", "-y")
			},
		},
		{
			Name:    "mas",
			Detect:  func() bool { return isOS("darwin") && has("mas") },
			Command: "mas upgrade",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "mas", "upgrade")
			},
		},
		{
			Name:        "softwareupdate",
			Description: "macOS system updates (lists only; does not install)",
			Risk:        "manual",
			Detect:      func() bool { return isOS("darwin") && has("softwareupdate") },
			Command:     "softwareupdate -l",
			Run: func(ctx context.Context) (string, error) {
				// List only: installing macOS updates can prompt/reboot, so we never
				// start them implicitly.
				out, err := runCmd(ctx, "softwareupdate", "-l")
				return out, err
			},
		},
	}
}

func isRoot() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	return os.Geteuid() == 0
}

func join(args []string) string {
	s := ""
	for i, a := range args {
		if i > 0 {
			s += " "
		}
		s += a
	}
	return s
}

func runPrivileged(ctx context.Context, name string, args ...string) (string, error) {
	if isRoot() || runtime.GOOS == "windows" {
		return runCmd(ctx, name, args...)
	}
	if has("sudo") {
		all := append([]string{name}, args...)
		return runCmd(ctx, "sudo", all...)
	}
	return runCmd(ctx, name, args...)
}
