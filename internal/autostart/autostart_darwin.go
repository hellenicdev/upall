//go:build darwin

package autostart

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

const launchdLabel = "dev.hellenic.upall.autostart"

func plistPath() string {
	return filepath.Join(homeDir(), "Library", "LaunchAgents", launchdLabel+".plist")
}

func logPath() string {
	return filepath.Join(homeDir(), "Library", "Logs", "upall-autostart.log")
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return os.Getenv("HOME")
	}
	return h
}

func install(exe string, args []string) (Status, error) {
	path := plistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Status{}, fmt.Errorf("create LaunchAgents directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(logPath()), 0o755); err != nil {
		return Status{}, fmt.Errorf("create log directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(launchdPlist(exe, args)), 0o644); err != nil {
		return Status{}, fmt.Errorf("write LaunchAgent: %w", err)
	}

	uid := strconv.Itoa(os.Getuid())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Replace any previous registration; bootstrap fails if the label is loaded.
	_, _ = runner.Run(ctx, "launchctl", "bootout", "gui/"+uid, path)
	if out, err := runner.Run(ctx, "launchctl", "bootstrap", "gui/"+uid, path); err != nil {
		return Status{}, fmt.Errorf("load LaunchAgent: %v: %s", err, strings.TrimSpace(out))
	}

	return Status{
		Installed: true,
		Backend:   "launchd LaunchAgent (RunAtLoad)",
		Detail:    commandLine(exe, args),
	}, nil
}

func uninstall() (Status, error) {
	path := plistPath()
	uid := strconv.Itoa(os.Getuid())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, _ = runner.Run(ctx, "launchctl", "bootout", "gui/"+uid, path)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return Status{}, fmt.Errorf("remove LaunchAgent: %w", err)
	}
	return Status{Installed: false, Backend: "none"}, nil
}

func status() (Status, error) {
	path := plistPath()
	if _, err := os.Stat(path); err != nil {
		return Status{Installed: false, Backend: "none"}, nil
	}
	loaded := false
	uid := strconv.Itoa(os.Getuid())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := runner.Run(ctx, "launchctl", "print", "gui/"+uid+"/"+launchdLabel); err == nil {
		loaded = true
	}
	st := Status{
		Installed: true,
		Backend:   "launchd LaunchAgent",
		Detail:    path,
	}
	if !loaded {
		st.Detail += " (not loaded in the current session)"
	}
	return st, nil
}

func launchdPlist(exe string, args []string) string {
	var argXML strings.Builder
	for _, a := range args {
		argXML.WriteString("    <string>")
		argXML.WriteString(xmlEscape(a))
		argXML.WriteString("</string>\n")
	}

	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + xmlEscape(launchdLabel) + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlEscape(exe) + `</string>
` + argXML.String() + `  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <false/>
  <key>ProcessType</key>
  <string>Background</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>` + xmlEscape(launchdPATH()) + `</string>
  </dict>
  <key>StandardOutPath</key>
  <string>` + xmlEscape(logPath()) + `</string>
  <key>StandardErrorPath</key>
  <string>` + xmlEscape(logPath()) + `</string>
</dict>
</plist>
`
}

// launchdPATH keeps Homebrew and user-local tools visible: launchd starts jobs
// with a minimal PATH that does not include them.
func launchdPATH() string {
	return pathWithDirs(
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/opt/local/bin",
		filepath.Join(homeDir(), ".local", "bin"),
	)
}
