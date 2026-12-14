package updaters

import (
	"context"
	"runtime"
)

// packageManagerUpdaters covers cross-platform package managers / app stores.
func packageManagerUpdaters() []Updater {
	return []Updater{
		{
			Name:        "nix-env",
			Description: "Nix user environment packages",
			Detect:      func() bool { return has("nix-env") && !has("home-manager") },
			Command:     "nix-channel --update && nix-env -u '*'",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runCmd(ctx, "nix-channel", "--update")
				combined := out1
				if err != nil {
					return combined, err
				}
				out2, err := runCmd(ctx, "nix-env", "-u", "*")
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
			Name:        "home-manager",
			Description: "Nix Home Manager",
			Detect:      func() bool { return has("home-manager") },
			Command:     "nix-channel --update && home-manager switch",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runCmd(ctx, "nix-channel", "--update")
				combined := out1
				if err != nil {
					return combined, err
				}
				out2, err := runCmd(ctx, "home-manager", "switch")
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
			Name: "nix-flake",
			Detect: func() bool {
				// Only trigger if nix is present and user has a common flake profile.
				if !has("nix") {
					return false
				}
				// Avoid guessing; only run when a default profile flake is in use is hard to detect.
				// Skip automatic flake upgrades to avoid surprising users.
				return false
			},
			Command: "nix profile upgrade --all",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "nix", "profile", "upgrade", "--all")
			},
		},
		{
			Name:    "asdf",
			Detect:  func() bool { return has("asdf") },
			Command: "asdf plugin update --all",
			Run: func(ctx context.Context) (string, error) {
				out1, err := runCmd(ctx, "asdf", "update")
				combined := out1
				if err != nil {
					// asdf update may fail when installed via package manager; continue.
					combined += "\n(asdf update: " + err.Error() + ")"
				}
				out2, err2 := runCmd(ctx, "asdf", "plugin", "update", "--all")
				if out2 != "" {
					if combined != "" {
						combined += "\n"
					}
					combined += out2
				}
				return combined, err2
			},
		},
		{
			Name:    "mise",
			Detect:  func() bool { return has("mise") },
			Command: "mise self-update -y && mise upgrade",
			Run: func(ctx context.Context) (string, error) {
				var combined string
				out1, err1 := runCmd(ctx, "mise", "self-update", "-y")
				if out1 != "" {
					combined = out1
				}
				if err1 != nil {
					// self-update may be unavailable (package-managed install); continue.
					if combined != "" {
						combined += "\n"
					}
					combined += "(mise self-update: " + err1.Error() + ")"
				}
				out2, err2 := runCmd(ctx, "mise", "upgrade")
				if out2 != "" {
					if combined != "" {
						combined += "\n"
					}
					combined += out2
				}
				return combined, err2
			},
		},
		{
			Name:        "vscode-extensions",
			Description: "VS Code extensions",
			Detect:      func() bool { return has("code") },
			Command:     "code --update-extensions",
			Run: func(ctx context.Context) (string, error) {
				// When upall is started with sudo, run VS Code as the original user.
				// VS Code refuses to run as root unless --no-sandbox/--user-data-dir
				// are passed, which is unsafe and would target the wrong profile.
				return runAsInvokingUser(ctx, "code", "--update-extensions")
			},
		},
		{
			Name:        "vscode-insiders-extensions",
			Description: "VS Code Insiders extensions",
			Detect:      func() bool { return has("code-insiders") },
			Command:     "code-insiders --update-extensions",
			Run: func(ctx context.Context) (string, error) {
				return runAsInvokingUser(ctx, "code-insiders", "--update-extensions")
			},
		},
		{
			Name:        "antigravity-extensions",
			Description: "Antigravity extensions",
			Detect:      func() bool { return has("antigravity") && runtime.GOOS != "windows" },
			Command:     "antigravity --update-extensions",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "antigravity", "--update-extensions")
			},
		},
		{
			Name:        "firmware",
			Description: "Firmware updates (lists only; does not install)",
			Risk:        "manual",
			Detect:      func() bool { return isOS("linux") && has("fwupdmgr") },
			Command:     "fwupdmgr refresh && fwupdmgr get-updates",
			Run: func(ctx context.Context) (string, error) {
				// Don't auto-install firmware; just refresh metadata and list updates.
				out1, err := runPrivileged(ctx, "fwupdmgr", "refresh", "--force")
				combined := out1
				if err != nil {
					// refresh can fail (no network/metadata) - still try get-updates
					combined += "\n(refresh: " + err.Error() + ")"
				}
				out2, err2 := runCmd(ctx, "fwupdmgr", "get-updates")
				if out2 != "" {
					if combined != "" {
						combined += "\n"
					}
					combined += out2
				}
				// "no updates" may exit non-zero depending on version; treat as soft.
				if err2 != nil && (containsIgnoreCase(out2, "no updatable") || containsIgnoreCase(out2, "no updates")) {
					return combined, nil
				}
				return combined, err2
			},
		},
		{
			Name:        "wsl",
			Description: "Windows Subsystem for Linux",
			// The wsl.exe in WindowsApps is a stub present even when WSL is not
			// installed. `wsl --status` succeeds only when WSL is actually available.
			Detect:  func() bool { return isOS("windows") && has("wsl") && quickOK("wsl", "--status") },
			Command: "wsl --update",
			Run: func(ctx context.Context) (string, error) {
				return runCmd(ctx, "wsl", "--update")
			},
		},
	}
}

func containsIgnoreCase(s, sub string) bool {
	return len(s) >= len(sub) && (stringContainsFold(s, sub))
}

func stringContainsFold(s, sub string) bool {
	// simple case-insensitive contains without importing strings again in a weird way
	S, T := []rune(s), []rune(sub)
	if len(T) == 0 {
		return true
	}
	for i := 0; i+len(T) <= len(S); i++ {
		match := true
		for j := 0; j < len(T); j++ {
			a, b := S[i+j], T[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
