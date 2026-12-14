package updaters

import (
	"context"
	"strings"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

type Updater struct {
	// Name shown in output (e.g. "brew", "apt").
	Name string
	// Description is a short human label shown in --list.
	Description string
	// Detect returns true when this updater is applicable on the current machine.
	Detect func() bool
	// Command is a human-readable description of what will run.
	Command string
	// Run performs the update.
	Run func(ctx context.Context) (string, error)
	// Timeout overrides the default per-updater timeout when > 0.
	Timeout time.Duration
	// Risk marks updaters that can be disruptive (OS upgrades, firmware, etc.).
	// They are still run by default when detected, but the CLI surfaces the risk.
	Risk string
}

func (u Updater) Execute(ctx context.Context, defaultTimeout time.Duration) runner.Result {
	start := time.Now()
	res := runner.Result{Name: u.Name, Command: u.Command}
	if u.Detect == nil || !u.Detect() {
		res.Skipped = true
		res.Duration = time.Since(start)
		return res
	}
	timeout := defaultTimeout
	if u.Timeout > 0 {
		timeout = u.Timeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := u.Run(runCtx)
	res.Output = out
	res.Err = err
	res.Duration = time.Since(start)
	if err != nil {
		if pe, ok := err.(*partialError); ok {
			res.Warning = pe.Warning()
			// Partial errors are warnings by default (non-zero exit from the
			// underlying tool, but useful work may have completed).
			res.Err = nil
			return res
		}
		if w := classifyWarning(out, err); w != "" {
			res.Warning = w
			// Known environment/network issues are warnings by default.
			res.Err = nil
			return res
		}
	}
	return res
}

type partialError struct {
	err    error
	output string
}

func (p *partialError) Error() string { return p.err.Error() }
func (p *partialError) Unwrap() error { return p.err }
func (p *partialError) Warning() string {
	lower := strings.ToLower(p.output)
	switch {
	case strings.Contains(lower, "installer failed") && strings.Contains(lower, "0x80072ee2"):
		return "some packages failed to download (network/timeout); others may have upgraded — re-run to retry"
	case strings.Contains(lower, "unable to remove portable package as it has been modified"):
		return "some portable packages were modified locally; rerun those with --force via winget"
	case strings.Contains(lower, "different install technology"):
		return "some packages changed install technology; uninstall/reinstall those packages manually"
	default:
		return "some items failed, but others may have been updated — see output for details"
	}
}

// classifyWarning turns known environment/configuration failures into
// user-actionable warnings instead of hard failures.
func classifyWarning(out string, err error) string {
	lower := strings.ToLower(out + "\n" + err.Error())
	switch {
	case strings.Contains(lower, "err_pnpm_global_bin_dir_not_in_path"),
		strings.Contains(lower, "global bin directory") && strings.Contains(lower, "not in path"):
		return "pnpm global bin directory is not on PATH (run `pnpm setup` and reopen your terminal)"
	case strings.Contains(lower, "0x80072ee2"),
		strings.Contains(lower, "timed out"),
		strings.Contains(lower, "timeout was reached"),
		strings.Contains(lower, "could not resolve host"),
		strings.Contains(lower, "temporary failure in name resolution"),
		strings.Contains(lower, "connection reset"):
		return "network or download error; retry later or run this updater by itself"
	case strings.Contains(lower, "unable to remove portable package as it has been modified"):
		return "a portable package was modified locally; rerun with --force for that package"
	case strings.Contains(lower, "different install technology"),
		strings.Contains(lower, "installer type does not match"):
		return "package install technology changed; uninstall the old package and install the new version manually"
	case (strings.Contains(lower, "eacces") || strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted")) &&
		(strings.Contains(lower, "npm update -g") || strings.Contains(lower, "node_modules") && strings.Contains(lower, "npm err!")):
		return "permission denied updating global npm packages; if npm uses a system prefix, run `sudo npm update -g` or move npm globals to a user-owned prefix (then rerun `upall` without sudo)"
	case strings.Contains(lower, "access is denied"),
		strings.Contains(lower, "permission denied"),
		strings.Contains(lower, "operation not permitted"):
		return "permission denied; try an elevated shell or fix ownership for that tool"
	case strings.Contains(lower, "another instance") && strings.Contains(lower, "running"):
		return "another instance of this package manager is running; close it and retry"
	case strings.Contains(lower, "no such file or directory") && strings.Contains(lower, "sdkman"):
		return "SDKMAN init script not found; reinstall or skip this updater"
	case strings.Contains(lower, "nothing to update"),
		strings.Contains(lower, "no packages to upgrade"),
		strings.Contains(lower, "already up to date"),
		strings.Contains(lower, "everything is up to date"):
		return ""
	default:
		return ""
	}
}
