//go:build experimental

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/hellenicdev/upall/internal/apps"
)

const experimentalBuild = true

func runExecutables(args []string) int {
	fs := flag.NewFlagSet("executables", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	var (
		check          = fs.Bool("check", false, "Report available updates and exit with code 2 if any are available")
		apply          = fs.Bool("apply", false, "Download, verify, and install available updates")
		yes            = fs.Bool("yes", false, "Do not prompt when used with --apply")
		dryRun         = fs.Bool("dry-run", false, "Alias for --check")
		only           = fs.String("only", "", "Comma-separated application IDs to consider")
		exclude        = fs.String("exclude", "", "Comma-separated application IDs to skip")
		timeout        = fs.Duration("timeout", 20*time.Minute, "Per-application download/install timeout")
		noColor        = fs.Bool("no-color", false, "Disable colored output")
		verbose        = fs.Bool("verbose", false, "Show source URLs and installer details")
		strict         = fs.Bool("strict", false, "Exit with code 1 on warnings")
		includeBeta    = fs.Bool("include-beta", false, "Include prerelease versions")
		includeUnknown = fs.Bool("include-unknown", false, "List installed applications without a catalog entry")
		allowUnsigned  = fs.String("allow-unsigned", "", "Comma-separated application IDs whose unsigned installers may run")
		catalogOnly    = fs.Bool("catalog", false, "List the built-in application catalog and exit")
		help           = fs.Bool("help", false, "Show this help")
	)
	fs.Usage = func() { printExecutablesUsage(fs) }

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *help {
		fs.Usage()
		return 0
	}
	if *check && *apply {
		fmt.Fprintln(os.Stderr, "error: --check and --apply cannot be used together")
		return 2
	}
	if *dryRun && *apply {
		fmt.Fprintln(os.Stderr, "error: --dry-run and --apply cannot be used together")
		return 2
	}
	if *dryRun {
		*check = true
	}
	if *yes && !*apply {
		fmt.Fprintln(os.Stderr, "error: --yes requires --apply")
		return 2
	}

	color := !*noColor && os.Getenv("NO_COLOR") == "" && supportsColor()
	printExecutablesBanner(color)

	if !apps.Supported() {
		fmt.Fprintf(os.Stderr, "error: %s\n", apps.UnsupportedReason())
		return 1
	}

	cat, err := apps.LoadCatalog()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if *catalogOnly {
		printCatalog(cat, color)
		return 0
	}

	onlySet := splitSet(*only)
	excludeSet := splitSet(*exclude)
	allowUnsignedSet := splitSet(*allowUnsigned)
	for name, set := range map[string]map[string]bool{
		"--only":           onlySet,
		"--exclude":        excludeSet,
		"--allow-unsigned": allowUnsignedSet,
	} {
		var unknown []string
		for id := range set {
			if !cat.Has(id) {
				unknown = append(unknown, id)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			fmt.Fprintf(os.Stderr, "error: %s contains unknown application ID(s): %s\n", name, strings.Join(unknown, ", "))
			fmt.Fprintf(os.Stderr, "Known IDs: %s\n", strings.Join(cat.SortedIDs(), ", "))
			return 2
		}
	}
	for id := range onlySet {
		if excludeSet[id] {
			fmt.Fprintf(os.Stderr, "error: application %q is listed in both --only and --exclude\n", id)
			return 2
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	installed, err := apps.Discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: scan installed applications: %v\n", err)
		return 1
	}

	opts := apps.Options{
		IncludeBeta:    *includeBeta,
		IncludeUnknown: *includeUnknown,
		Only:           onlySet,
		Exclude:        excludeSet,
		AllowUnsigned:  allowUnsignedSet,
		Timeout:        *timeout,
	}
	plans := apps.BuildPlans(ctx, cat, installed, opts)
	printPlans(plans, color, *verbose)

	actionable := countActionable(plans)
	if actionable == 0 {
		fmt.Printf("\n%s\n", dim(color, "No updates available."))
		return exitForPlans(plans, *strict)
	}

	if *check {
		fmt.Printf("\n%s %d update(s) available. Re-run with %s to install.\n",
			yellow(color, "!"), actionable, bold(color, "--apply"))
		if hasPlanErrors(plans) {
			return 1
		}
		if *strict && hasPlanWarnings(plans) {
			return 1
		}
		return 2
	}

	if !*apply {
		if !stdinIsTerminal() {
			fmt.Printf("\n%s\n", dim(color, "No changes made. Re-run with --apply to install updates."))
			return exitForPlans(plans, *strict)
		}
		if !askYesNo(fmt.Sprintf("\nApply %d update(s)? [y/N] ", actionable)) {
			fmt.Println("No changes made.")
			return exitForPlans(plans, *strict)
		}
	} else if !*yes {
		if !stdinIsTerminal() {
			fmt.Fprintln(os.Stderr, "error: refusing to apply non-interactively without --yes")
			return 2
		}
		if !askYesNo(fmt.Sprintf("\nApply %d update(s)? [y/N] ", actionable)) {
			fmt.Println("No changes made.")
			return exitForPlans(plans, *strict)
		}
	}

	results := apps.Apply(ctx, cat, plans, opts)
	printResults(results, color, *verbose)
	return exitForResults(results, plans, *strict)
}

func printExecutablesBanner(color bool) {
	fmt.Println(red(color, "EXPERIMENTAL — NOT STABLE"))
	fmt.Println("upall executables downloads and runs third-party installers. It can break,")
	fmt.Println("corrupt, or downgrade applications, lose settings, or fail halfway. There is")
	fmt.Println("no automatic rollback. Do not run it unattended. Back up important data first.")
	fmt.Println("Report breakage: https://github.com/hellenicdev/upall/issues")
	fmt.Println()
}

func printExecutablesUsage(fs *flag.FlagSet) {
	out := fs.Output()
	fmt.Fprintln(out, "Update stand-alone Windows applications from their official release source.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "EXPERIMENTAL — NOT STABLE. This command can break or corrupt applications.")
	fmt.Fprintln(out, "It is included only in pre-release builds. Use --check first, and back up data.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Usage:")
	fmt.Fprintln(out, "  upall executables [flags]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Flags:")
	fs.PrintDefaults()
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Examples:")
	fmt.Fprintln(out, "  upall executables                          Scan and prompt before changing anything")
	fmt.Fprintln(out, "  upall executables --check                  Report updates; exit 2 if any are available")
	fmt.Fprintln(out, "  upall executables --apply --yes            Install updates without a prompt")
	fmt.Fprintln(out, "  upall executables --only audacity,obs-studio --apply")
	fmt.Fprintln(out, "  upall executables --catalog                Show the built-in catalog")
}

func printCatalog(cat *apps.Catalog, color bool) {
	entries := cat.Entries()
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	fmt.Printf("%s (%d)\n\n", bold(color, "Built-in application catalog"), len(entries))
	fmt.Printf("%-22s %-11s %-44s %s\n", "ID", "BACKEND", "SOURCE", "NAME")
	for _, entry := range entries {
		source := ""
		switch entry.Backend {
		case apps.BackendDirect:
			if entry.Source != nil {
				source = "github " + entry.Source.Repo
			}
		case apps.BackendWinget:
			source = "winget " + entry.Winget
		case apps.BackendSelf:
			source = "self-updater"
		}
		fmt.Printf("%-22s %-11s %-44s %s\n", entry.ID, entry.Backend, source, entry.Name)
	}
	fmt.Println()
	fmt.Println(dim(color, "Direct entries download and verify the vendor installer. Winget entries use winget manifests."))
}

func printPlans(plans []apps.Plan, color bool, verbose bool) {
	fmt.Printf("%s %s\n", bold(color, "upall executables"), dim(color, fmt.Sprintf("(%s/%s, Windows only)", runtime.GOOS, runtime.GOARCH)))

	var catalogPlans []apps.Plan
	var unknown []apps.Plan
	for _, p := range plans {
		if p.Unknown {
			unknown = append(unknown, p)
		} else {
			catalogPlans = append(catalogPlans, p)
		}
	}

	if len(catalogPlans) == 0 {
		fmt.Println("\nNo cataloged applications detected.")
	} else {
		fmt.Println()
		fmt.Printf("%-22s %-12s %-12s %-38s %s\n",
			bold(color, "APP"), bold(color, "INSTALLED"), bold(color, "LATEST"), bold(color, "SOURCE"), bold(color, "STATUS"))
		for _, p := range catalogPlans {
			latest := p.LatestVersion
			if latest == "" {
				latest = "-"
			}
			source := p.Source
			if source == "" {
				source = "-"
			}
			fmt.Printf("%-22s %-12s %-12s %-38s %s\n",
				truncate(p.ID, 22), truncate(p.InstalledVersion, 12), truncate(latest, 12),
				truncate(source, 38), statusText(p, color))
			if verbose {
				if p.SourceDetail != "" {
					fmt.Printf("  asset:   %s\n", p.SourceDetail)
				}
				if p.ReleaseURL != "" {
					fmt.Printf("  release: %s\n", p.ReleaseURL)
				}
				if p.Asset.URL != "" {
					fmt.Printf("  url:     %s\n", p.Asset.URL)
				}
				if p.Notes != "" {
					fmt.Printf("  note:    %s\n", p.Notes)
				}
			}
		}
	}

	var notes []string
	for _, p := range catalogPlans {
		if p.Warning != "" {
			notes = append(notes, p.ID+": "+p.Warning)
		}
		if p.Reason != "" && p.Status != apps.StatusUpdate && p.Status != apps.StatusCurrent {
			notes = append(notes, p.ID+": "+p.Reason)
		}
		if p.Status == apps.StatusUpdate && p.AllowUnsigned {
			notes = append(notes, p.ID+": unsigned installers are allowed by --allow-unsigned")
		}
	}
	if len(notes) > 0 {
		fmt.Println()
		fmt.Println(bold(color, "Notes:"))
		for _, note := range notes {
			fmt.Printf("  - %s\n", note)
		}
	}

	if len(unknown) > 0 {
		fmt.Println()
		fmt.Printf("%s\n", bold(color, "Other installed applications (no catalog entry):"))
		limit := len(unknown)
		if limit > 40 {
			limit = 40
		}
		for _, p := range unknown[:limit] {
			version := p.InstalledVersion
			if version == "" {
				version = "unknown"
			}
			publisher := p.App.Publisher
			if publisher == "" {
				publisher = "unknown publisher"
			}
			fmt.Printf("  %-32s %-14s %s\n", truncate(p.Name, 32), truncate(version, 14), publisher)
		}
		if len(unknown) > limit {
			fmt.Printf("  ... and %d more\n", len(unknown)-limit)
		}
	}

	if len(catalogPlans) > 0 {
		printPlanSummary(catalogPlans, color)
	}
}

func printPlanSummary(plans []apps.Plan, color bool) {
	var updates, current, self, skipped, unsupported, failed int
	for _, p := range plans {
		switch p.Status {
		case apps.StatusUpdate:
			updates++
		case apps.StatusCurrent:
			current++
		case apps.StatusSelf:
			self++
		case apps.StatusSkipped:
			skipped++
		case apps.StatusUnsupported:
			unsupported++
		case apps.StatusError:
			failed++
		}
	}
	fmt.Println()
	fmt.Printf("%s  %s  %s  %s  %s  %s\n",
		bold(color, "Summary:"),
		yellow(color, fmt.Sprintf("%d update(s)", updates)),
		green(color, fmt.Sprintf("%d up to date", current)),
		dim(color, fmt.Sprintf("%d self-updating", self)),
		dim(color, fmt.Sprintf("%d skipped", skipped)),
		dim(color, fmt.Sprintf("%d unsupported", unsupported)))
	if failed > 0 {
		fmt.Printf("%s %d app(s) could not be checked.\n", red(color, "!"), failed)
	}

	if updates > 0 && !apps.Elevated() {
		var needs []string
		for _, p := range plans {
			if p.Actionable && p.NeedsElevation {
				needs = append(needs, p.ID)
			}
		}
		if len(needs) > 0 {
			fmt.Printf("\n%s Installed for all users; run upall from an elevated terminal to update:\n", yellow(color, "!"))
			fmt.Printf("  %s\n", strings.Join(needs, ", "))
		}
	}
}

func statusText(p apps.Plan, color bool) string {
	switch p.Status {
	case apps.StatusUpdate:
		return yellow(color, "update")
	case apps.StatusCurrent:
		return green(color, "up to date")
	case apps.StatusSelf:
		return dim(color, "self-updating")
	case apps.StatusSkipped:
		return yellow(color, "skipped")
	case apps.StatusUnsupported:
		return dim(color, "unsupported")
	case apps.StatusError:
		return red(color, "error")
	default:
		return string(p.Status)
	}
}

func printResults(results []apps.Result, color bool, verbose bool) {
	if len(results) == 0 {
		return
	}
	fmt.Println()
	for _, result := range results {
		switch result.Action {
		case "updated":
			fmt.Printf("%s %-22s %s -> %s (%s)\n",
				green(color, "✓"), result.Plan.ID,
				result.Plan.InstalledVersion, result.Plan.LatestVersion,
				result.Duration.Round(time.Millisecond))
			if result.Warning != "" {
				fmt.Printf("  %s %s\n", yellow(color, "WARN"), result.Warning)
			}
			if verbose && strings.TrimSpace(result.Output) != "" {
				printIndented(result.Output, 4)
			}
		case "skipped":
			fmt.Printf("%s %-22s %s\n", yellow(color, "-"), result.Plan.ID, result.Warning)
		case "failed":
			fmt.Printf("%s %-22s %v\n", red(color, "✗"), result.Plan.ID, result.Err)
			if verbose && strings.TrimSpace(result.Output) != "" {
				printIndented(result.Output, 4)
			}
		}
	}

	var updated, failed, skipped int
	for _, result := range results {
		switch result.Action {
		case "updated":
			updated++
		case "failed":
			failed++
		case "skipped":
			skipped++
		}
	}
	fmt.Printf("\n%s  %s  %s  %s\n",
		bold(color, "Summary:"),
		green(color, fmt.Sprintf("%d updated", updated)),
		red(color, fmt.Sprintf("%d failed", failed)),
		dim(color, fmt.Sprintf("%d skipped", skipped)))
}

func countActionable(plans []apps.Plan) int {
	n := 0
	for _, p := range plans {
		if p.Actionable {
			n++
		}
	}
	return n
}

func hasPlanErrors(plans []apps.Plan) bool {
	for _, p := range plans {
		if p.Status == apps.StatusError {
			return true
		}
	}
	return false
}

func hasPlanWarnings(plans []apps.Plan) bool {
	for _, p := range plans {
		if p.Warning != "" {
			return true
		}
	}
	return false
}

func exitForPlans(plans []apps.Plan, strict bool) int {
	warned := false
	for _, p := range plans {
		if p.Status == apps.StatusError {
			return 1
		}
		if p.Warning != "" {
			warned = true
		}
	}
	if strict && warned {
		return 1
	}
	return 0
}

func exitForResults(results []apps.Result, plans []apps.Plan, strict bool) int {
	failed := false
	warned := false
	for _, result := range results {
		if result.Err != nil {
			failed = true
		}
		if result.Warning != "" {
			warned = true
		}
	}
	for _, p := range plans {
		if p.Status == apps.StatusError {
			failed = true
		}
		if p.Warning != "" {
			warned = true
		}
	}
	if failed {
		return 1
	}
	if strict && warned {
		return 1
	}
	return 0
}

func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func askYesNo(prompt string) bool {
	fmt.Print(prompt)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		fmt.Println()
		return false
	}
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n <= 3 {
		return string(runes[:n])
	}
	return string(runes[:n-3]) + "..."
}
