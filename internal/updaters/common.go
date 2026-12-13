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
