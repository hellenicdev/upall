package updaters

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// toolUpdaters covers common developer/user tools with their own update mechanisms.
func toolUpdaters() []Updater {
	return []Updater{
		{
			Name:        "uv",
			Description: "uv (standalone installs only)",
			Detect:      func() bool { return has("uv") && uvIsStandalone() },
			Command:     "uv self update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "uv", "self", "update")
			},
		},
		{
			Name:        "fisher",
			Description: "Fish shell plugins (fisher)",
			Detect:      func() bool { return has("fish") && has("fisher") },
			Command:     "fisher update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "fish", "-c", "fisher update")
			},
		},
		{
			Name:        "tldr",
			Description: "tldr pages cache",
			Detect:      func() bool { return has("tldr") },
			Command:     "tldr --update",
			Run: func(ctx context.Context) (string, error) {
				// Different tldr clients use different flags.
				out, err := runCmd(ctx, "tldr", "--update")
				if err != nil {
					out2, err2 := runCmd(ctx, "tldr", "-u")
					if err2 == nil {
						return out2, nil
					}
					return out + "\n" + out2, err
				}
				return out, nil
			},
		},
		{
			Name:        "chezmoi",
			Description: "chezmoi dotfiles/source state",
			Detect:      func() bool { return has("chezmoi") },
			Command:     "chezmoi update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "chezmoi", "update")
			},
		},
		{
			Name:        "nvim-lazy",
			Description: "Neovim plugins (lazy.nvim)",
			Detect: func() bool {
				if !has("nvim") {
					return false
				}
				// Detect lazy.nvim
				data := os.Getenv("XDG_DATA_HOME")
				if data == "" {
					data = filepath.Join(home(), ".local", "share")
				}
				return dirExists(filepath.Join(data, "nvim", "lazy"))
			},
			Command: "nvim --headless '+Lazy! sync' +qa",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "nvim", "--headless", "+Lazy! sync", "+qa")
			},
		},
		{
			Name:        "git-for-windows",
			Description: "Git for Windows",
			Detect:      func() bool { return runtime.GOOS == "windows" && has("git") && has("git-update-git-for-windows") },
			Command:     "git update-git-for-windows -y",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "git", "update-git-for-windows", "-y")
			},
		},
	}
}

func uvIsStandalone() bool {
	lp, err := lookPath("uv")
	if err != nil {
		return false
	}
	lower := strings.ToLower(filepath.ToSlash(lp))
	if strings.Contains(lower, "/homebrew/") || strings.Contains(lower, "cellar/") || strings.Contains(lower, "\\scoop\\") || strings.Contains(lower, "chocolatey") || strings.Contains(lower, "/pipx/") {
		return false
	}
	return true
}

func pipxHasSelfUpdate() bool { return false }
