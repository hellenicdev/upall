// Package apps implements the experimental `upall executables` feature.
//
// It discovers stand-alone Windows applications, matches them against a small
// embedded catalog, resolves the latest official release, and (only when the
// user explicitly asks) downloads, verifies, and installs updates.
//
// The package is intentionally conservative: it never guesses an application's
// identity, never downgrades, and never runs an installer without a verified
// publisher signature unless the user opts in for that specific app.
package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

// Scope describes where an application is installed.
type Scope string

const (
	ScopeUser    Scope = "user"
	ScopeMachine Scope = "machine"
	ScopeUnknown Scope = "unknown"
)

// Backend is how an application is updated.
type Backend string

const (
	BackendWinget Backend = "winget"
	BackendDirect Backend = "direct"
	BackendSelf   Backend = "self-updater"
)

// Status is the outcome of planning one application.
type Status string

const (
	StatusUpdate      Status = "update"
	StatusCurrent     Status = "up to date"
	StatusSelf        Status = "self-updating"
	StatusSkipped     Status = "skipped"
	StatusUnsupported Status = "unsupported"
	StatusError       Status = "error"
)

// InstalledApp is a neutral record produced by discovery.
type InstalledApp struct {
	CatalogID            string
	Name                 string
	Version              string
	Publisher            string
	InstallLocation      string
	DisplayIcon          string
	UninstallString      string
	QuietUninstallString string
	Scope                Scope
	ManagedBy            string
	RegistryPath         string
	ProcessNames         []string
}

// Asset is the concrete file selected from a release.
type Asset struct {
	Name       string
	URL        string
	Digest     string
	Size       int64
	Kind       string
	SilentArgs []string
}

// Plan is a single application's update decision.
type Plan struct {
	ID               string
	Name             string
	Backend          Backend
	PackageID        string
	InstalledVersion string
	LatestVersion    string
	Source           string
	SourceDetail     string
	Status           Status
	Reason           string
	Warning          string
	Actionable       bool
	NeedsElevation   bool
	AllowUnsigned    bool
	RequireSignature bool
	RequireDigest    bool
	SignerContains   string
	Asset            Asset
	ReleaseURL       string
	StaleCache       bool
	Unknown          bool
	App              InstalledApp
	Installs         []InstalledApp
	ProcessNames     []string
	Notes            string
}

// Options controls planning and applying.
type Options struct {
	IncludeBeta    bool
	IncludeUnknown bool
	Only           map[string]bool
	Exclude        map[string]bool
	AllowUnsigned  map[string]bool
	Timeout        time.Duration
	CacheDir       string
	Resolver       *Resolver
}

// Result is the outcome of applying one plan.
type Result struct {
	Plan     Plan
	Action   string
	Output   string
	Err      error
	Warning  string
	Duration time.Duration
}

// Signature is the Authenticode result for a downloaded installer.
type Signature struct {
	Status     string
	Subject    string
	Thumbprint string
	Valid      bool
}

// Elevated reports whether the current process has administrator rights.
func Elevated() bool { return isElevated() }

// BuildPlans matches installed applications against the catalog and resolves
// the latest version for each match. It performs no downloads and makes no
// changes.
func BuildPlans(ctx context.Context, cat *Catalog, installed []InstalledApp, opts Options) []Plan {
	if cat == nil {
		return nil
	}
	resolver := opts.Resolver
	if resolver == nil {
		resolver = NewResolver()
	}
	if opts.CacheDir != "" {
		resolver.CacheDir = opts.CacheDir
	}

	grouped := map[string][]InstalledApp{}
	var unknown []InstalledApp
	for _, app := range installed {
		entry := cat.Match(app)
		if entry == nil {
			unknown = append(unknown, app)
			continue
		}
		grouped[entry.ID] = append(grouped[entry.ID], app)
	}

	plans := make([]Plan, 0, len(grouped))
	for _, entry := range cat.entries {
		if opts.Exclude[entry.ID] {
			continue
		}
		if len(opts.Only) > 0 && !opts.Only[entry.ID] {
			continue
		}
		installs := grouped[entry.ID]
		if len(installs) == 0 {
			continue
		}
		plans = append(plans, planForEntry(ctx, entry, installs, opts, resolver))
	}

	if opts.IncludeUnknown {
		sort.Slice(unknown, func(i, j int) bool {
			return strings.ToLower(unknown[i].Name) < strings.ToLower(unknown[j].Name)
		})
		for _, app := range unknown {
			plans = append(plans, Plan{
				ID:               app.CatalogID,
				Name:             app.Name,
				InstalledVersion: app.Version,
				LatestVersion:    "-",
				Source:           app.ManagedBy,
				Status:           StatusUnsupported,
				Reason:           "no catalog entry",
				Unknown:          true,
				App:              app,
				Installs:         []InstalledApp{app},
				ProcessNames:     app.ProcessNames,
			})
		}
	}
	return plans
}

func planForEntry(ctx context.Context, entry *catalogEntry, installs []InstalledApp, opts Options, resolver *Resolver) Plan {
	best := pickBest(installs)
	p := Plan{
		ID:               entry.ID,
		Name:             entry.Name,
		Backend:          entry.Backend,
		PackageID:        entry.Winget,
		InstalledVersion: strings.TrimSpace(best.Version),
		Source:           sourceLabel(entry),
		Status:           StatusUnsupported,
		App:              best,
		Installs:         installs,
		ProcessNames:     entry.ProcessNames,
		Notes:            entry.Notes,
	}

	if len(installs) > 1 {
		versions := make([]string, 0, len(installs))
		for _, a := range installs {
			versions = append(versions, a.Version)
		}
		sort.Strings(versions)
		p.Warning = fmt.Sprintf("multiple installations detected (%s); using %s",
			strings.Join(uniqueStrings(versions), ", "), best.Version)
	}

	if entry.Backend == BackendSelf {
		p.Status = StatusSelf
		p.LatestVersion = "-"
		p.Reason = "this application updates itself; upall will not touch it"
		return p
	}

	if p.InstalledVersion == "" {
		p.LatestVersion = "-"
		p.Status = StatusSkipped
		p.Reason = "installed version is unknown"
		return p
	}

	if best.ManagedBy != "" && !(entry.Backend == BackendWinget && best.ManagedBy == "winget") {
		p.LatestVersion = "-"
		p.Status = StatusSkipped
		p.Reason = fmt.Sprintf("managed by %s; plain `upall` handles it", best.ManagedBy)
		return p
	}

	switch entry.Backend {
	case BackendWinget:
		p.NeedsElevation = best.Scope == ScopeMachine
		if !runner.LookPath("winget") {
			p.LatestVersion = "-"
			p.Status = StatusUnsupported
			p.Reason = "winget is not available on PATH"
			return p
		}
		latest, err := WingetLatest(ctx, entry.Winget)
		if err != nil {
			p.LatestVersion = "-"
			p.Status = StatusError
			p.Reason = err.Error()
			return p
		}
		p.LatestVersion = latest
		p.Source = "winget " + entry.Winget
		setComparison(&p)
		return p

	case BackendDirect:
		p.NeedsElevation = best.Scope != ScopeUser
		if entry.Source == nil {
			p.LatestVersion = "-"
			p.Status = StatusUnsupported
			p.Reason = "catalog entry has no release source"
			return p
		}
		owner, repo, err := SplitRepo(entry.Source.Repo)
		if err != nil {
			p.LatestVersion = "-"
			p.Status = StatusUnsupported
			p.Reason = err.Error()
			return p
		}
		releases, stale, err := resolver.Releases(ctx, owner, repo)
		if err != nil {
			p.LatestVersion = "-"
			p.Status = StatusError
			p.Reason = err.Error()
			return p
		}
		p.StaleCache = stale
		if stale {
			p.Warning = appendWarning(p.Warning, "using cached release data because GitHub could not be reached")
		}
		release, version, err := chooseRelease(releases, entry, opts.IncludeBeta)
		if err != nil {
			p.LatestVersion = "-"
			p.Status = StatusUnsupported
			p.Reason = err.Error()
			return p
		}
		asset, spec, err := selectAsset(entry, release)
		if err != nil {
			p.LatestVersion = "-"
			p.Status = StatusUnsupported
			p.Reason = err.Error()
			return p
		}
		digest, err := digestSHA256(asset.Digest)
		if err != nil {
			p.LatestVersion = "-"
			p.Status = StatusUnsupported
			p.Reason = err.Error()
			return p
		}
		p.LatestVersion = version
		p.ReleaseURL = release.HTMLURL
		p.Asset = Asset{
			Name:       asset.Name,
			URL:        asset.BrowserDownloadURL,
			Digest:     digest,
			Size:       asset.Size,
			Kind:       spec.Kind,
			SilentArgs: append([]string(nil), spec.SilentArgs...),
		}
		p.SourceDetail = asset.Name
		if hint := installerKindHint(best); hint != "" && hint != spec.Kind {
			p.Warning = appendWarning(p.Warning,
				fmt.Sprintf("installed copy appears to use the %s installer, but the update uses %s; the old version may be left behind", hint, spec.Kind))
		}
		if entry.Trust != nil {
			p.RequireSignature = entry.Trust.RequireSignature
			p.RequireDigest = entry.Trust.RequireDigest
			p.SignerContains = entry.Trust.SignerContains
		}
		p.AllowUnsigned = opts.AllowUnsigned[entry.ID]
		if p.RequireDigest && digest == "" {
			p.LatestVersion = version
			p.Status = StatusSkipped
			p.Reason = "release does not publish a SHA-256 digest; refusing to install"
			return p
		}
		setComparison(&p)
		return p

	default:
		p.LatestVersion = "-"
		p.Status = StatusUnsupported
		p.Reason = "unknown backend " + string(entry.Backend)
		return p
	}
}

func setComparison(p *Plan) {
	if strings.TrimSpace(p.LatestVersion) == "" || p.LatestVersion == "-" {
		p.Status = StatusUnsupported
		p.Reason = "could not determine the latest version"
		return
	}
	switch CompareVersions(p.InstalledVersion, p.LatestVersion) {
	case -1:
		p.Status = StatusUpdate
		p.Actionable = true
		if p.RequireSignature && !p.AllowUnsigned {
			p.Reason = "installer signature is required"
		}
		if p.AllowUnsigned {
			p.Reason = "unsigned installers allowed by --allow-unsigned"
		}
		if im, ok := majorVersion(p.InstalledVersion); ok {
			if lm, ok := majorVersion(p.LatestVersion); ok && im != lm {
				p.Warning = appendWarning(p.Warning,
					fmt.Sprintf("major version update (%d -> %d); review the release notes and back up data", im, lm))
			}
		}
	case 0:
		p.Status = StatusCurrent
	case 1:
		p.Status = StatusSkipped
		p.Reason = "installed version is newer than the latest release (no downgrade)"
	}
}

// Apply runs every actionable plan. It never stops at the first failure: one
// broken application must not block the rest.
func Apply(ctx context.Context, cat *Catalog, plans []Plan, opts Options) []Result {
	running, runningErr := runningImageNames(ctx)
	results := make([]Result, 0, len(plans))
	for _, p := range plans {
		if !p.Actionable {
			continue
		}
		results = append(results, applyOne(ctx, cat, p, opts, running, runningErr))
	}
	return results
}

func applyOne(ctx context.Context, cat *Catalog, p Plan, opts Options, running map[string]bool, runningErr error) (res Result) {
	start := time.Now()
	res.Plan = p
	defer func() {
		res.Duration = time.Since(start)
	}()

	if runningErr != nil {
		res.Action = "skipped"
		res.Warning = "could not check whether the application is running: " + runningErr.Error()
		return res
	}
	for _, name := range p.ProcessNames {
		if running[strings.ToLower(name)] {
			res.Action = "skipped"
			res.Warning = fmt.Sprintf("%s is running; close it and try again", name)
			return res
		}
	}

	if p.NeedsElevation && !isElevated() {
		res.Action = "failed"
		res.Err = fmt.Errorf("administrator privileges are required to update %s; run upall from an elevated terminal", p.Name)
		return res
	}

	appCtx := ctx
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		appCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	switch p.Backend {
	case BackendWinget:
		out, err := runWingetUpgrade(appCtx, p)
		res.Output = out
		if err != nil {
			res.Action = "failed"
			res.Err = err
			return res
		}
		res.Action = "updated"

	case BackendDirect:
		path, hash, err := downloadAsset(appCtx, p, opts)
		if err != nil {
			res.Action = "failed"
			res.Err = err
			return res
		}
		if p.Asset.Digest != "" {
			if !strings.EqualFold(p.Asset.Digest, hash) {
				res.Action = "failed"
				res.Err = fmt.Errorf("downloaded installer failed SHA-256 verification (got %s, want %s)", hash, p.Asset.Digest)
				return res
			}
		} else if p.RequireDigest {
			res.Action = "failed"
			res.Err = errors.New("release did not publish a SHA-256 digest; refusing to install")
			return res
		}

		if p.RequireSignature {
			sig, err := verifyAuthenticode(appCtx, path)
			if err != nil {
				res.Action = "failed"
				res.Err = fmt.Errorf("verify installer signature: %w", err)
				return res
			}
			switch {
			case sig.Valid && p.SignerContains != "" &&
				!strings.Contains(strings.ToLower(sig.Subject), strings.ToLower(p.SignerContains)):
				res.Action = "failed"
				res.Err = fmt.Errorf("installer is signed by %q, expected a signer containing %q", sig.Subject, p.SignerContains)
				return res
			case sig.Valid:
				// Trusted publisher.
			case p.AllowUnsigned:
				res.Warning = appendWarning(res.Warning, fmt.Sprintf("installer signature is %s; proceeding because --allow-unsigned %s was set", sig.Status, p.ID))
			default:
				res.Action = "failed"
				res.Err = fmt.Errorf("installer signature is %s; refusing to run it. Re-run with --allow-unsigned %s to accept the risk", sig.Status, p.ID)
				return res
			}
		}

		out, reboot, err := runInstaller(appCtx, p, path)
		res.Output = out
		if err != nil {
			res.Action = "failed"
			res.Err = err
			return res
		}
		if reboot {
			res.Warning = appendWarning(res.Warning, "the installer reports that a reboot is required")
		}
		res.Action = "updated"
		if out != "" {
			res.Output = fmt.Sprintf("%s\ninstaller kept at %s", out, path)
		} else {
			res.Output = "installer kept at " + path
		}

	default:
		res.Action = "failed"
		res.Err = fmt.Errorf("unsupported backend %q", p.Backend)
		return res
	}

	if res.Action == "updated" {
		if version, ok := refreshedVersion(ctx, cat, p.ID); ok && version != "" {
			if CompareVersions(version, p.LatestVersion) < 0 {
				res.Warning = appendWarning(res.Warning, fmt.Sprintf("installer completed but %s still reports %s (expected %s)", p.Name, version, p.LatestVersion))
			}
		}
	}
	return res
}

func refreshedVersion(ctx context.Context, cat *Catalog, id string) (string, bool) {
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", false
			case <-time.After(2 * time.Second):
			}
		}
		installed, err := Discover()
		if err != nil {
			continue
		}
		grouped := map[string][]InstalledApp{}
		for _, app := range installed {
			if entry := cat.Match(app); entry != nil {
				grouped[entry.ID] = append(grouped[entry.ID], app)
			}
		}
		if installs := grouped[id]; len(installs) > 0 {
			return pickBest(installs).Version, true
		}
	}
	return "", false
}

func runWingetUpgrade(ctx context.Context, p Plan) (string, error) {
	if p.PackageID == "" {
		return "", errors.New("no winget package ID")
	}
	return runner.Run(ctx, "winget",
		"upgrade",
		"--id", p.PackageID,
		"--exact",
		"--silent",
		"--include-unknown",
		"--accept-package-agreements",
		"--accept-source-agreements",
		"--disable-interactivity",
	)
}

func pickBest(installs []InstalledApp) InstalledApp {
	best := installs[0]
	for _, app := range installs[1:] {
		if CompareVersions(app.Version, best.Version) > 0 {
			best = app
		}
	}
	return best
}

func sourceLabel(entry *catalogEntry) string {
	switch entry.Backend {
	case BackendDirect:
		if entry.Source != nil {
			return "github " + entry.Source.Repo
		}
		return "direct"
	case BackendWinget:
		return "winget " + entry.Winget
	case BackendSelf:
		return "self-updater"
	default:
		return string(entry.Backend)
	}
}

func appendWarning(existing, add string) string {
	if existing == "" {
		return add
	}
	return existing + "; " + add
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// PlatformLabel is the os/arch key used by catalog asset maps.
func PlatformLabel() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// CompareVersions compares two version strings. It returns -1 if a < b, 0 if
// they are equal, and 1 if a > b. Numeric segments are compared numerically,
// so 2.5.30 > 2.5.3. A missing segment counts as zero; a trailing prerelease
// label makes a version lower than the plain release.
func CompareVersions(a, b string) int {
	at, bt := tokenizeVersion(a), tokenizeVersion(b)
	if len(at) == 0 && len(bt) == 0 {
		return 0
	}
	if len(at) == 0 {
		return -1
	}
	if len(bt) == 0 {
		return 1
	}
	n := len(at)
	if len(bt) > n {
		n = len(bt)
	}
	for i := 0; i < n; i++ {
		av := versionToken{numeric: true, text: "0"}
		if i < len(at) {
			av = at[i]
		}
		bv := versionToken{numeric: true, text: "0"}
		if i < len(bt) {
			bv = bt[i]
		}
		if av.numeric && bv.numeric {
			if c := compareNumeric(av.text, bv.text); c != 0 {
				return c
			}
			continue
		}
		if av.numeric != bv.numeric {
			if av.numeric {
				return 1
			}
			return -1
		}
		if av.text < bv.text {
			return -1
		}
		if av.text > bv.text {
			return 1
		}
	}
	return 0
}

type versionToken struct {
	numeric bool
	text    string
}

func tokenizeVersion(s string) []versionToken {
	s = strings.TrimSpace(s)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	s = s[start:]
	out := make([]versionToken, 0, 8)
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			out = append(out, versionToken{numeric: true, text: s[i:j]})
			i = j
		case isAlpha(c):
			j := i + 1
			for j < len(s) && isAlpha(s[j]) {
				j++
			}
			out = append(out, versionToken{numeric: false, text: strings.ToLower(s[i:j])})
			i = j
		default:
			i++
		}
	}
	return out
}

func isAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// majorVersion returns the first numeric segment of a version string.
func majorVersion(s string) (int, bool) {
	tokens := tokenizeVersion(s)
	if len(tokens) == 0 || !tokens[0].numeric {
		return 0, false
	}
	n, err := strconv.Atoi(tokens[0].text)
	if err != nil {
		return 0, false
	}
	return n, true
}

func compareNumeric(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if a == "" {
		a = "0"
	}
	if b == "" {
		b = "0"
	}
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

var versionLikeRE = regexp.MustCompile(`^[0-9][0-9A-Za-z._+-]*$`)

// ParseTagVersion extracts a version from a release tag using the catalog's
// named "version" group, falling back to the first capture group.
func ParseTagVersion(tag string, re *regexp.Regexp) (string, bool) {
	if re == nil {
		v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "v"))
		if versionLikeRE.MatchString(v) {
			return v, true
		}
		return "", false
	}
	m := re.FindStringSubmatch(strings.TrimSpace(tag))
	if m == nil {
		return "", false
	}
	if idx := re.SubexpIndex("version"); idx > 0 && idx < len(m) && m[idx] != "" {
		return strings.TrimPrefix(strings.TrimSpace(m[idx]), "v"), true
	}
	if len(m) == 2 && m[1] != "" {
		return strings.TrimPrefix(strings.TrimSpace(m[1]), "v"), true
	}
	return "", false
}

// DefaultCacheDir returns the directory used for release metadata and
// downloaded installers.
func DefaultCacheDir() string {
	if dir, err := os.UserCacheDir(); err == nil {
		return dir + string(os.PathSeparator) + "upall" + string(os.PathSeparator) + "executables"
	}
	return os.TempDir() + string(os.PathSeparator) + "upall-executables"
}
