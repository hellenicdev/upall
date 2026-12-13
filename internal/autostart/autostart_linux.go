//go:build linux

package autostart

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

const (
	unitName    = Name + ".service"
	desktopName = Name + ".desktop"
)

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return os.Getenv("HOME")
	}
	return h
}

func unitPath() string {
	return filepath.Join(homeDir(), ".config", "systemd", "user", unitName)
}

func desktopPath() string {
	return filepath.Join(homeDir(), ".config", "autostart", desktopName)
}

func install(exe string, args []string) (Status, error) {
	if systemdUserAvailable() {
		return installSystemd(exe, args)
	}
	return installDesktop(exe, args)
}

func installSystemd(exe string, args []string) (Status, error) {
	path := unitPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Status{}, fmt.Errorf("create systemd user directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(systemdUnit(exe, args)), 0o644); err != nil {
		return Status{}, fmt.Errorf("write systemd unit: %w", err)
	}
	// Remove a stale XDG entry so upall does not run twice.
	_ = os.Remove(desktopPath())

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if out, err := runner.Run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
		return Status{}, fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, strings.TrimSpace(out))
	}
	if out, err := runner.Run(ctx, "systemctl", "--user", "enable", "--now", unitName); err != nil {
		return Status{}, fmt.Errorf("enable %s: %v: %s", unitName, err, strings.TrimSpace(out))
	}
	return Status{
		Installed: true,
		Backend:   "systemd user service (starts at login)",
		Detail:    commandLine(exe, args),
	}, nil
}

func installDesktop(exe string, args []string) (Status, error) {
	path := desktopPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Status{}, fmt.Errorf("create autostart directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(desktopEntry(exe, args)), 0o644); err != nil {
		return Status{}, fmt.Errorf("write autostart entry: %w", err)
	}
	return Status{
		Installed: true,
		Backend:   "XDG autostart entry (starts with your desktop session)",
		Detail:    commandLine(exe, args),
	}, nil
}

func uninstall() (Status, error) {
	var errs []string
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if _, err := os.Stat(unitPath()); err == nil {
		if out, err := runner.Run(ctx, "systemctl", "--user", "disable", "--now", unitName); err != nil {
			errs = append(errs, fmt.Sprintf("disable %s: %v: %s", unitName, err, strings.TrimSpace(out)))
		}
	}
	if err := os.Remove(unitPath()); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Sprintf("remove unit: %v", err))
	}
	if err := os.Remove(desktopPath()); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Sprintf("remove desktop entry: %v", err))
	}
	if systemdUserAvailable() {
		_, _ = runner.Run(ctx, "systemctl", "--user", "daemon-reload")
	}

	if len(errs) > 0 {
		return Status{Installed: false, Backend: "none"}, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return Status{Installed: false, Backend: "none"}, nil
}

func status() (Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := os.Stat(unitPath()); err == nil {
		st := Status{
			Installed: true,
			Backend:   "systemd user service",
			Detail:    unitPath(),
		}
		if systemdUserAvailable() {
			if out, err := runner.Run(ctx, "systemctl", "--user", "is-enabled", unitName); err == nil {
				st.Detail += " (" + strings.TrimSpace(out) + ")"
			}
		}
		return st, nil
	}
	if _, err := os.Stat(desktopPath()); err == nil {
		return Status{
			Installed: true,
			Backend:   "XDG autostart entry",
			Detail:    desktopPath(),
		}, nil
	}
	return Status{Installed: false, Backend: "none"}, nil
}

// systemdUserAvailable checks that a systemd user manager is actually running
// (it is not in WSL without systemd, plain containers, or some minimal distros).
func systemdUserAvailable() bool {
	if !runner.LookPath("systemctl") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := runner.Run(ctx, "systemctl", "--user", "show-environment")
	return err == nil
}

func systemdUnit(exe string, args []string) string {
	var exec strings.Builder
	exec.WriteString(systemdQuote(exe))
	for _, a := range args {
		exec.WriteByte(' ')
		exec.WriteString(systemdQuote(a))
	}
	return `[Unit]
Description=upall autostart update
Documentation=https://github.com/hellenicdev/upall
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
Environment=` + systemdQuote("PATH="+loginPATH()) + `
ExecStart=` + exec.String() + `
Nice=10
IOSchedulingClass=idle
# Updates can take a while; upall enforces its own per-updater timeouts.
TimeoutStartSec=2h

[Install]
WantedBy=default.target
`
}

// loginPATH keeps common user-local install locations visible to the user
// service, which does not necessarily inherit the interactive shell PATH.
func loginPATH() string {
	return pathWithDirs(
		filepath.Join(homeDir(), ".local", "bin"),
		"/snap/bin",
		"/usr/local/bin",
	)
}

func desktopEntry(exe string, args []string) string {
	var exec strings.Builder
	exec.WriteString(desktopQuote(exe))
	for _, a := range args {
		exec.WriteByte(' ')
		exec.WriteString(desktopQuote(a))
	}
	return `[Desktop Entry]
Type=Application
Name=upall autostart
Comment=Update installed developer tools and package managers with upall
Exec=` + exec.String() + `
Terminal=false
NoDisplay=true
X-GNOME-Autostart-enabled=true
`
}

// systemdQuote quotes a single ExecStart argument. systemd supports C-style
// quoting, and % must be escaped as %% inside unit files.
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, "\n", " ")
	return `"` + r.Replace(s) + `"`
}

// desktopQuote quotes an Exec argument per the Desktop Entry spec.
func desktopQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`, "\n", " ")
	return `"` + r.Replace(s) + `"`
}
