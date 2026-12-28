package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/hellenicdev/upall/internal/autostart"
	"github.com/hellenicdev/upall/internal/runner"
	"github.com/hellenicdev/upall/internal/updaters"
)

var (
	version = "dev"
)

func main() {
	if handled, code := handleExecutablesCommand(os.Args[1:]); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}
	if handled, code := handleAutostartCommand(os.Args[1:]); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}

	var (
		listOnly   = flag.Bool("list", false, "List detected updaters and exit")
		dryRun     = flag.Bool("dry-run", false, "Show what would run without executing")
		only       = flag.String("only", "", "Comma-separated updater names to run (exact match)")
		exclude    = flag.String("exclude", "", "Comma-separated updater names to skip")
		timeout    = flag.Duration("timeout", 20*time.Minute, "Per-updater timeout (e.g. 10m, 90s)")
		verbose    = flag.Bool("verbose", false, "Print command output for successful updaters too")
		fullOutput = flag.Bool("full-output", false, "Print full untruncated output for every updater")
		noColor    = flag.Bool("no-color", false, "Disable colored output")
		parallel   = flag.Bool("parallel", false, "Run independent updaters in parallel (experimental)")
		strict     = flag.Bool("strict", false, "Exit with code 1 on warnings (partial failures/environment issues)")
		showVer    = flag.Bool("version", false, "Print version and exit")
	)
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "upall - update the tools installed on this machine\n\n")
		fmt.Fprintf(flag.CommandLine.Output(), "Usage:\n  upall [flags]\n  upall autostart <install|uninstall|status>\n  upall executables [flags]\n\nFlags:\n")
		flag.PrintDefaults()
		fmt.Fprintf(flag.CommandLine.Output(), "\nExamples:\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall                     Update everything detected on this machine\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall --dry-run           Preview the exact commands (no changes)\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall --list              Show what upall can detect\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall --only winget,scoop Run only selected updaters\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall --exclude winget    Skip selected updaters\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall --strict            Treat warnings as failures\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall --full-output       Show full untruncated output from every updater\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  upall autostart install   Run upall automatically at login\n")
		if experimentalBuild {
			fmt.Fprintf(flag.CommandLine.Output(), "  upall executables --check Preview updates for stand-alone Windows apps (experimental)\n")
		}
	}
	flag.Parse()

	if *showVer {
		channel := "stable"
		if experimentalBuild {
			channel = "experimental"
		}
		fmt.Printf("upall %s (%s/%s, %s)\n", versionString(), runtime.GOOS, runtime.GOARCH, channel)
		return
	}

	color := !*noColor && supportsColor()

	all := updaters.All()
	selected := filter(all, *only, *exclude)

	detected := make([]updaters.Updater, 0, len(selected))
	for _, u := range selected {
		if u.Detect != nil && u.Detect() {
			detected = append(detected, u)
		}
	}

	if *listOnly {
		printList(selected, color)
		return
	}

	if len(detected) == 0 {
		fmt.Println("No supported updaters detected for this selection.")
		fmt.Println("Run `upall --list` to see what upall knows about.")
		fmt.Println("Tip: use --only/--exclude to adjust the selection.")
		return
	}

	fmt.Printf("%s %s\n", bold(color, "upall"), dim(color, fmt.Sprintf("(%d updaters detected, %s/%s)", len(detected), runtime.GOOS, runtime.GOARCH)))
	if *dryRun {
		fmt.Println(dim(color, "Dry run - nothing will be executed."))
	}
	fmt.Println()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var results []runner.Result
	if *parallel {
		results = runParallel(ctx, detected, *timeout, *dryRun)
		if *fullOutput {
			for i, r := range results {
				fmt.Printf("\n--- [%d/%d] %s (%s) ---\n", i+1, len(results), r.Name, r.Status())
				switch {
				case strings.TrimSpace(r.Output) != "":
					printIndented(r.Output, 0, true)
				case r.Err != nil:
					printIndented(r.Err.Error(), 0, true)
				case r.Warning != "":
					printIndented(r.Warning, 0, true)
				default:
					fmt.Println("(no output)")
				}
			}
		}
	} else {
		results = runSequential(ctx, detected, *timeout, *dryRun, *verbose, *fullOutput, color)
	}

	// Summary
	fmt.Println()
	// Full outputs were already printed inline; skip the summary's duplicate dump.
	printSummary(results, color, *verbose && !*fullOutput)

	// Exit code
	failed := 0
	warned := 0
	for _, r := range results {
		if r.Warning != "" {
			warned++
			if *strict {
				failed++
			}
			continue
		}
		if r.Err != nil {
			failed++
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
	_ = warned
}

func versionString() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return version
}

// handleExecutablesCommand intercepts the experimental subcommand before flag
// parsing. Stable builds still recognize the name so users get a clear message
// instead of a confusing flag error.
func handleExecutablesCommand(args []string) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	if strings.EqualFold(args[0], "executables") {
		return true, runExecutables(args[1:])
	}
	return false, 0
}

// handleAutostartCommand intercepts subcommands before flag parsing so that
// `upall autostart ...` does not conflict with the update flags.
func handleAutostartCommand(args []string) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	switch strings.ToLower(args[0]) {
	case "autostart":
		return true, runAutostart(args[1:])
	case "install-autostart":
		return true, runAutostart(append([]string{"install"}, args[1:]...))
	case "uninstall-autostart":
		return true, runAutostart([]string{"uninstall"})
	case "autostart-status":
		return true, runAutostart([]string{"status"})
	}
	return false, 0
}

func runAutostart(args []string) int {
	color := supportsColor() && os.Getenv("NO_COLOR") == ""
	if len(args) == 0 {
		printAutostartUsage()
		return 2
	}

	action := strings.ToLower(args[0])
	rest := args[1:]

	switch action {
	case "help", "-h", "--help":
		printAutostartUsage()
		return 0

	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "error: `upall autostart status` takes no arguments\n")
			return 2
		}
		st, err := autostart.CurrentStatus()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if !st.Installed {
			fmt.Printf("%s autostart is not installed.\n", bold(color, "upall"))
			fmt.Printf("Install it with: %s\n", bold(color, "upall autostart install"))
			return 1
		}
		fmt.Printf("%s autostart is installed.\n", green(color, "✓"))
		fmt.Printf("  Backend: %s\n", st.Backend)
		if st.Detail != "" {
			fmt.Printf("  Detail:  %s\n", st.Detail)
		}
		fmt.Printf("Remove it with: %s\n", bold(color, "upall autostart uninstall"))
		return 0

	case "install":
		extra, ok := autostartExtraArgs(rest)
		if !ok {
			fmt.Fprintln(os.Stderr, "error: unexpected arguments. Use `upall autostart install [-- extra upall flags]`.")
			return 2
		}
		st, err := autostart.Install(extra)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		fmt.Printf("%s autostart installed.\n", green(color, "✓"))
		fmt.Printf("  Backend: %s\n", st.Backend)
		fmt.Printf("  Command: %s\n", st.Detail)
		fmt.Println()
		fmt.Println(dim(color, "upall will now run once at login as your user, without elevation."))
		fmt.Println(dim(color, "System-level updates may still prompt for credentials or be skipped."))
		fmt.Printf("Remove it with: %s\n", bold(color, "upall autostart uninstall"))
		return 0

	case "uninstall", "remove":
		if len(rest) > 0 {
			fmt.Fprintln(os.Stderr, "error: `upall autostart uninstall` takes no arguments")
			return 2
		}
		st, err := autostart.Uninstall()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if st.Installed {
			fmt.Printf("%s autostart is still installed: %s\n", yellow(color, "!"), st.Backend)
			return 1
		}
		fmt.Printf("%s autostart removed.\n", green(color, "✓"))
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown autostart command %q\n\n", action)
		printAutostartUsage()
		return 2
	}
}

// autostartExtraArgs accepts extra upall flags only after `--` so they cannot
// be confused with autostart's own arguments.
func autostartExtraArgs(args []string) ([]string, bool) {
	if len(args) == 0 {
		return nil, true
	}
	if args[0] != "--" {
		return nil, false
	}
	return args[1:], true
}

func printAutostartUsage() {
	fmt.Println("Manage running upall automatically at login.")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  upall autostart install                  Install a per-user login entry")
	fmt.Println("  upall autostart install -- <flags>       Run a narrower update set at login")
	fmt.Println("  upall autostart status                   Show the current autostart entry")
	fmt.Println("  upall autostart uninstall                Remove the autostart entry")
	fmt.Println()
	fmt.Println("Examples:")
	fmt.Println("  upall autostart install -- --exclude winget")
	fmt.Println("  upall autostart install -- --only scoop,npm-global")
}

func runSequential(ctx context.Context, detected []updaters.Updater, timeout time.Duration, dryRun bool, verbose bool, fullOutput bool, color bool) []runner.Result {
	results := make([]runner.Result, 0, len(detected))
	for i, u := range detected {
		prefix := fmt.Sprintf("[%d/%d]", i+1, len(detected))
		fmt.Printf("%s %s\n", dim(color, prefix), bold(color, u.Name))
		fmt.Printf("      %s\n", dim(color, u.Command))

		if dryRun {
			results = append(results, runner.Result{Name: u.Name, Command: u.Command, Skipped: true})
			continue
		}

		res := u.Execute(ctx, timeout)
		results = append(results, res)

		switch {
		case res.Warning != "":
			fmt.Printf("      %s %s\n", yellow(color, "WARN"), dim(color, fmt.Sprintf("(%s)", res.Duration.Round(time.Millisecond))))
			fmt.Printf("      %s\n", yellow(color, res.Warning))
			if (verbose || fullOutput) && strings.TrimSpace(res.Output) != "" {
				printIndented(res.Output, 6, fullOutput)
			}
		case res.Err != nil:
			fmt.Printf("      %s %s\n", red(color, "FAILED"), dim(color, fmt.Sprintf("(%s)", res.Duration.Round(time.Millisecond))))
			if msg := strings.TrimSpace(res.Output); msg != "" {
				printIndented(msg, 6, fullOutput)
			} else {
				printIndented(res.Err.Error(), 6, fullOutput)
			}
		case res.Skipped:
			fmt.Printf("      %s\n", yellow(color, "skipped"))
		default:
			fmt.Printf("      %s %s\n", green(color, "ok"), dim(color, fmt.Sprintf("(%s)", res.Duration.Round(time.Millisecond))))
			if (verbose || fullOutput) && strings.TrimSpace(res.Output) != "" {
				printIndented(res.Output, 6, fullOutput)
			}
		}
		// Check for cancellation.
		if ctx.Err() != nil {
			fmt.Printf("\n%s\n", yellow(color, "Interrupted - stopping remaining updaters."))
			break
		}
	}
	return results
}

func runParallel(ctx context.Context, detected []updaters.Updater, timeout time.Duration, dryRun bool) []runner.Result {
	type item struct {
		idx int
		res runner.Result
	}
	ch := make(chan item, len(detected))
	for i, u := range detected {
		i, u := i, u
		go func() {
			if dryRun {
				ch <- item{idx: i, res: runner.Result{Name: u.Name, Command: u.Command, Skipped: true}}
				return
			}
			ch <- item{idx: i, res: u.Execute(ctx, timeout)}
		}()
	}
	results := make([]runner.Result, len(detected))
	for range detected {
		it := <-ch
		results[it.idx] = it.res
		fmt.Printf("[%d/%d] %s: %s\n", it.idx+1, len(detected), it.res.Name, it.res.Status())
	}
	return results
}

func filter(all []updaters.Updater, only, exclude string) []updaters.Updater {
	onlySet := splitSet(only)
	excludeSet := splitSet(exclude)
	out := make([]updaters.Updater, 0, len(all))
	for _, u := range all {
		name := strings.ToLower(u.Name)
		if len(onlySet) > 0 {
			if !onlySet[name] {
				continue
			}
		}
		if excludeSet[name] {
			continue
		}
		out = append(out, u)
	}
	return out
}

func splitSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if part != "" {
			m[part] = true
		}
	}
	return m
}

func printList(all []updaters.Updater, color bool) {
	detected := []updaters.Updater{}
	rest := []updaters.Updater{}
	for _, u := range all {
		if u.Detect != nil && u.Detect() {
			detected = append(detected, u)
		} else {
			rest = append(rest, u)
		}
	}

	fmt.Printf("%s\n", bold(color, "Detected"))
	if len(detected) == 0 {
		fmt.Println("  (none)")
	} else {
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		for _, u := range detected {
			desc := u.Description
			if desc == "" {
				desc = u.Command
			}
			risk := ""
			if u.Risk != "" {
				risk = "  " + yellow(color, "["+u.Risk+"]")
			}
			fmt.Fprintf(tw, "  %s\t%s%s\n", green(color, u.Name), dim(color, desc), risk)
		}
		tw.Flush()
	}

	fmt.Printf("\n%s\n", bold(color, "Available (not detected)"))
	sort.Slice(rest, func(i, j int) bool { return rest[i].Name < rest[j].Name })
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for _, u := range rest {
		desc := u.Description
		if desc == "" {
			desc = u.Command
		}
		fmt.Fprintf(tw, "  %s\t%s\n", dim(color, u.Name), dim(color, desc))
	}
	tw.Flush()

	fmt.Println()
	fmt.Println(dim(color, "Tip: use --dry-run to preview commands, or --only name1,name2 to run a subset."))
}

func printSummary(results []runner.Result, color bool, verbose bool) {
	var okCount, failed, skipped, warned int
	for _, r := range results {
		switch {
		case r.Skipped:
			skipped++
		case r.Warning != "":
			warned++
		case r.Err != nil:
			failed++
		default:
			okCount++
		}
	}
	fmt.Printf("%s  %s  %s  %s  %s\n",
		bold(color, "Summary:"),
		green(color, fmt.Sprintf("%d ok", okCount)),
		yellow(color, fmt.Sprintf("%d warnings", warned)),
		red(color, fmt.Sprintf("%d failed", failed)),
		dim(color, fmt.Sprintf("%d skipped", skipped)),
	)

	if verbose {
		for _, r := range results {
			if r.Skipped || r.Err != nil || r.Warning != "" || strings.TrimSpace(r.Output) == "" {
				continue
			}
			fmt.Printf("\n--- %s ---\n%s\n", r.Name, r.Output)
		}
	}

	if warned > 0 {
		fmt.Printf("\n%s\n", bold(color, "Warnings:"))
		for _, r := range results {
			if r.Warning == "" {
				continue
			}
			fmt.Printf("  - %s: %s\n", r.Name, r.Warning)
		}
	}

	if failed > 0 {
		fmt.Printf("\n%s\n", bold(color, "Failed updaters:"))
		for _, r := range results {
			if r.Err == nil || r.Warning != "" {
				continue
			}
			fmt.Printf("  - %s: %s\n", r.Name, r.Err)
		}
	}
}

func printIndented(s string, spaces int, full bool) {
	pad := strings.Repeat(" ", spaces)
	lines := strings.Split(s, "\n")
	max := 40
	if !full && len(lines) > max {
		// show head + tail
		head := lines[:20]
		tail := lines[len(lines)-15:]
		for _, l := range head {
			fmt.Println(pad + l)
		}
		fmt.Println(pad + fmt.Sprintf("... (%d lines omitted) ...", len(lines)-35))
		for _, l := range tail {
			fmt.Println(pad + l)
		}
		return
	}
	for _, l := range lines {
		fmt.Println(pad + l)
	}
}

func supportsColor() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	term := os.Getenv("TERM")
	if term == "dumb" {
		return false
	}
	// On Windows, modern terminals support ANSI; also check for WT_SESSION/ConEmu/ANSICON.
	if runtime.GOOS == "windows" {
		if os.Getenv("WT_SESSION") != "" || os.Getenv("ANSICON") != "" || os.Getenv("ConEmuANSI") == "ON" || os.Getenv("TERM_PROGRAM") != "" {
			return true
		}
		// Windows 10+ generally supports VT sequences, but we can't easily probe.
		// Default to true on windows since Go's cmd output usually goes through VT-capable terminals now.
		return true
	}
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func wrap(code, s string, color bool) string {
	if !color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}
func bold(color bool, s string) string   { return wrap("1", s, color) }
func dim(color bool, s string) string    { return wrap("2", s, color) }
func red(color bool, s string) string    { return wrap("31", s, color) }
func green(color bool, s string) string  { return wrap("32", s, color) }
func yellow(color bool, s string) string { return wrap("33", s, color) }
