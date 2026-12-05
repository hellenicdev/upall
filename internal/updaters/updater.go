package updaters

import (
	"context"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

type Updater struct {
	// Name shown in output (e.g. "brew", "apt").
	Name string
	// Detect returns true when this updater is applicable on the current machine.
	Detect func() bool
	// Command is a human-readable description of what will run.
	Command string
	// Run performs the update.
	Run func(ctx context.Context) (string, error)
	// Timeout overrides the default per-updater timeout when > 0.
	Timeout time.Duration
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
	return res
}
