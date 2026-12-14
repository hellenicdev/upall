// Package autostart installs a per-user login/boot entry that runs upall
// automatically. It uses the native mechanism on each OS:
//
//   - Windows: Task Scheduler logon trigger (falls back to the HKCU Run key)
//   - macOS:   launchd LaunchAgent (RunAtLoad)
//   - Linux:   systemd user service, or an XDG autostart .desktop entry
//
// Everything is per-user. No system-wide services, no admin rights required in
// the common case.
package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Name is the stable identifier used for the task/service/file on every OS.
const Name = "upall-autostart"

// Status describes the current autostart state.
type Status struct {
	Installed bool
	Backend   string
	Detail    string
}

// Executable returns the absolute path of the running upall binary.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	return exe, nil
}

// Install registers upall to run once per login. extraArgs are appended to the
// standard arguments (--no-color) and are useful for narrowing what runs at
// login, e.g. []string{"--exclude", "winget"}.
//
// Installing again replaces an existing entry, so the command is idempotent.
func Install(extraArgs []string) (Status, error) {
	exe, err := Executable()
	if err != nil {
		return Status{}, fmt.Errorf("locate upall executable: %w", err)
	}
	if err := validateExtraArgs(extraArgs); err != nil {
		return Status{}, err
	}
	if err := checkStablePath(exe); err != nil {
		return Status{}, err
	}
	args := append([]string{"--no-color"}, extraArgs...)
	return install(exe, args)
}

// Uninstall removes the autostart entry from every supported backend.
func Uninstall() (Status, error) {
	return uninstall()
}

// CurrentStatus reports whether an autostart entry exists.
func CurrentStatus() (Status, error) {
	return status()
}

// validateExtraArgs keeps subcommands out of the unattended login entry. In
// particular, autostart must never run the experimental `executables` command.
func validateExtraArgs(args []string) error {
	for _, arg := range args {
		switch strings.ToLower(strings.TrimSpace(arg)) {
		case "executables":
			return fmt.Errorf("refusing to add the experimental `upall executables` command to autostart; it must only run interactively")
		case "autostart":
			return fmt.Errorf("refusing to nest an autostart subcommand inside the login entry")
		}
	}
	return nil
}

// checkStablePath refuses to pin autostart to a throwaway build directory,
// which would leave a broken entry as soon as the directory is cleaned up.
func checkStablePath(exe string) error {
	for _, temp := range pathVariants(os.TempDir()) {
		for _, e := range pathVariants(exe) {
			if pathWithin(temp, e) {
				return fmt.Errorf("refusing to create autostart for a temporary binary (%s); install upall to a stable path first", exe)
			}
		}
	}
	return nil
}

// pathVariants returns the cleaned, absolute, and symlink-resolved forms of a
// path. Temporary directories differ between these on macOS (/var vs
// /private/var) and Windows (8.3 short names vs long names), so comparisons
// have to try each representation.
func pathVariants(p string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = filepath.Clean(v)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	add(p)
	if abs, err := filepath.Abs(p); err == nil {
		add(abs)
	}
	add(resolveExistingPrefix(p))
	return out
}

// resolveExistingPrefix resolves symlinks and short names for the longest
// existing ancestor of p, then re-appends the part that does not exist yet.
func resolveExistingPrefix(p string) string {
	p = filepath.Clean(p)
	var tail []string
	cur := p
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func pathWithin(parent, child string) bool {
	parent = strings.ToLower(filepath.Clean(parent))
	child = strings.ToLower(filepath.Clean(child))
	return child == parent || strings.HasPrefix(child, parent+string(os.PathSeparator))
}

// commandLine renders a human-readable command line for status output.
func commandLine(exe string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteForDisplay(exe))
	for _, a := range args {
		parts = append(parts, quoteForDisplay(a))
	}
	return strings.Join(parts, " ")
}

// quoteForDisplay renders a value for human-readable status output.
func quoteForDisplay(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, " \t\"'") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

// pathWithDirs appends extra directories to the current PATH, skipping
// duplicates. Login managers often start with a minimal PATH, so capturing the
// install-time PATH (plus well-known install prefixes) keeps detection working.
func pathWithDirs(extra ...string) string {
	path := os.Getenv("PATH")
	sep := string(os.PathListSeparator)
	seen := map[string]bool{}
	for _, p := range filepath.SplitList(path) {
		if p != "" {
			seen[p] = true
		}
	}
	var add []string
	for _, d := range extra {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		add = append(add, d)
	}
	if len(add) == 0 {
		return path
	}
	if path == "" {
		return strings.Join(add, sep)
	}
	return path + sep + strings.Join(add, sep)
}

// xmlEscape escapes text for an XML element/attribute value.
func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}
