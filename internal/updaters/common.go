package updaters

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

func has(name string) bool { return runner.LookPath(name) }

func lookPath(name string) (string, error) { return exec.LookPath(name) }

func isOS(goos ...string) bool {
	for _, o := range goos {
		if runtime.GOOS == o {
			return true
		}
	}
	return false
}

// invokingUser returns the original user name when the process is running as
// root via sudo. It returns "" when not applicable.
func invokingUser() string {
	if runtime.GOOS == "windows" || !isRoot() {
		return ""
	}
	u := os.Getenv("SUDO_USER")
	if u == "" || u == "root" {
		return ""
	}
	return u
}

// runAsInvokingUser runs a command as the user who invoked sudo. This keeps
// user-scoped tools (editors, pnpm/yarn globals) operating on the original
// user's home and permissions when upall itself was started with sudo.
func runAsInvokingUser(ctx context.Context, name string, args ...string) (string, error) {
	return runAsInvokingUserEnv(ctx, nil, name, args...)
}

func runAsInvokingUserEnv(ctx context.Context, extra map[string]string, name string, args ...string) (string, error) {
	user := invokingUser()
	if user == "" {
		return runCmdEnv(ctx, extra, name, args...)
	}
	resolved := name
	if p, err := exec.LookPath(name); err == nil {
		resolved = p
	}
	env := map[string]string{}
	for k, v := range extra {
		env[k] = v
	}
	// Preserve PATH so the resolved binary and its siblings remain usable after
	// sudo drops the environment.
	if _, ok := env["PATH"]; !ok {
		if p := os.Getenv("PATH"); p != "" {
			env["PATH"] = p
		}
	}
	// Avoid leaking root's HOME into user-scoped tools.
	if _, ok := env["HOME"]; !ok {
		if h := os.Getenv("HOME"); h != "" && !strings.HasPrefix(filepath.Clean(h), "/root") {
			env["HOME"] = h
		}
	}

	cmdArgs := []string{"-H", "-u", user, "--"}
	if len(env) > 0 {
		cmdArgs = append(cmdArgs, "env")
		for k, v := range env {
			cmdArgs = append(cmdArgs, k+"="+v)
		}
	}
	cmdArgs = append(cmdArgs, resolved)
	cmdArgs = append(cmdArgs, args...)
	if has("sudo") {
		return runCmd(ctx, "sudo", cmdArgs...)
	}
	if has("runuser") {
		ru := []string{"-u", user, "--"}
		if len(env) > 0 {
			ru = append(ru, "env")
			for k, v := range env {
				ru = append(ru, k+"="+v)
			}
		}
		ru = append(ru, resolved)
		ru = append(ru, args...)
		return runCmd(ctx, "runuser", ru...)
	}
	return runCmdEnv(ctx, extra, name, args...)
}

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// All returns the built-in updaters in a sensible order.
func All() []Updater {
	var out []Updater
	out = append(out, systemUpdaters()...)
	out = append(out, packageManagerUpdaters()...)
	out = append(out, languageUpdaters()...)
	out = append(out, toolUpdaters()...)
	out = append(out, dockerUpdaters()...)
	return out
}

func shellCmd(ctx context.Context, cmd string) (string, error) {
	return runner.Shell(ctx, cmd)
}

func runCmd(ctx context.Context, name string, args ...string) (string, error) {
	return runner.Run(ctx, name, args...)
}

func runCmdEnv(ctx context.Context, env map[string]string, name string, args ...string) (string, error) {
	return runner.RunEnv(ctx, env, name, args...)
}

func runCmdInDir(ctx context.Context, dir string, name string, args ...string) (string, error) {
	return runner.RunInDir(ctx, dir, name, args...)
}

// quickOK runs a fast probe with a short timeout and reports success.
func quickOK(name string, args ...string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := runner.Run(ctx, name, args...)
	return err == nil
}

// quickOut runs a fast probe and returns trimmed stdout/stderr.
func quickOut(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return runner.Run(ctx, name, args...)
}

func quickOutEnv(extra map[string]string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return runner.RunEnv(ctx, extra, name, args...)
}

// prependPath returns PATH with dir prepended.
func prependPath(dir string) string {
	if dir == "" {
		return os.Getenv("PATH")
	}
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// expandHome resolves a leading ~.
func expandHome(p string) string {
	if p == "~" {
		return home()
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		return filepath.Join(home(), p[2:])
	}
	return p
}
