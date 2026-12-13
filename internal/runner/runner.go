package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type Result struct {
	Name     string
	Command  string
	Output   string
	Err      error
	Skipped  bool
	Warning  string
	Duration time.Duration
}

func (r Result) OK() bool {
	return r.Err == nil && !r.Skipped
}

func (r Result) Status() string {
	switch {
	case r.Skipped:
		return "skip"
	case r.Err != nil:
		return "fail"
	case r.Warning != "":
		return "warn"
	default:
		return "ok"
	}
}

// LookPath reports whether name is available on PATH.
func LookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Run executes a command. On Windows, .cmd/.bat shims (npm, scoop, etc.) are
// invoked via cmd.exe so they execute reliably.
func Run(ctx context.Context, name string, args ...string) (string, error) {
	return RunEnv(ctx, nil, name, args...)
}

// RunEnv is like Run but adds or overrides environment variables for the child.
func RunEnv(ctx context.Context, extra map[string]string, name string, args ...string) (string, error) {
	return RunEnvInDir(ctx, extra, "", name, args...)
}

// RunInDir is like Run but starts the child in dir.
func RunInDir(ctx context.Context, dir string, name string, args ...string) (string, error) {
	return RunEnvInDir(ctx, nil, dir, name, args...)
}

// RunEnvInDir is like RunEnv but also sets the child's working directory.
func RunEnvInDir(ctx context.Context, extra map[string]string, dir string, name string, args ...string) (string, error) {
	cmd := command(ctx, name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	cmd.Env = mergeEnv(os.Environ(), extra)
	if dir != "" {
		cmd.Dir = dir
	}
	err := cmd.Run()
	out := strings.TrimSpace(buf.String())
	if err != nil {
		if out != "" {
			return out, fmt.Errorf("%w: %s", err, tail(out, 4000))
		}
		return out, err
	}
	return out, nil
}

func mergeEnv(base []string, extra map[string]string) []string {
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]bool, len(extra))
	for _, kv := range base {
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			out = append(out, kv)
			continue
		}
		key := kv[:eq]
		matched := ""
		for ek := range extra {
			if strings.EqualFold(key, ek) {
				matched = ek
				break
			}
		}
		if matched != "" {
			out = append(out, matched+"="+extra[matched])
			seen[matched] = true
			continue
		}
		out = append(out, kv)
	}
	for k, v := range extra {
		if !seen[k] {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		if lp, err := exec.LookPath(name); err == nil {
			lower := strings.ToLower(lp)
			if strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat") {
				all := append([]string{"/c", lp}, args...)
				return exec.CommandContext(ctx, "cmd.exe", all...)
			}
			if strings.HasSuffix(lower, ".ps1") {
				all := append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", lp}, args...)
				return exec.CommandContext(ctx, "powershell.exe", all...)
			}
		}
	}
	return exec.CommandContext(ctx, name, args...)
}

// Shell runs a shell command string in a cross-platform way.
func Shell(ctx context.Context, command string) (string, error) {
	if runtime.GOOS == "windows" {
		// Prefer pwsh, fall back to powershell, then cmd.
		if LookPath("pwsh") {
			return Run(ctx, "pwsh", "-NoProfile", "-NonInteractive", "-Command", command)
		}
		if LookPath("powershell") {
			return Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", command)
		}
		return Run(ctx, "cmd", "/C", command)
	}
	// Unix: use the user's shell when available, else sh.
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "sh"
	}
	return Run(ctx, sh, "-lc", command)
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "... " + s[len(s)-n:]
}
