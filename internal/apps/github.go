package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hellenicdev/upall/internal/runner"
)

const maxReleaseBody = 8 << 20

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
	ContentType        string `json:"content_type"`
}

type releaseCache struct {
	FetchedAt time.Time       `json:"fetchedAt"`
	ETag      string          `json:"etag,omitempty"`
	Releases  []githubRelease `json:"releases"`
}

// Resolver fetches and caches release metadata from GitHub. Its fields are
// exported so tests can point it at an httptest server.
type Resolver struct {
	Client   *http.Client
	APIBase  string
	CacheDir string
	TTL      time.Duration
	Now      func() time.Time
	Token    string
}

// NewResolver reads an optional GitHub token from the environment. Anonymous
// access works but is limited to 60 requests per hour.
func NewResolver() *Resolver {
	token := os.Getenv("UPALL_GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GH_TOKEN")
	}
	return &Resolver{
		Client:   &http.Client{Timeout: 60 * time.Second},
		APIBase:  "https://api.github.com",
		CacheDir: DefaultCacheDir(),
		TTL:      6 * time.Hour,
		Now:      time.Now,
		Token:    token,
	}
}

func (r *Resolver) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Resolver) ttl() time.Duration {
	if r != nil && r.TTL > 0 {
		return r.TTL
	}
	return 6 * time.Hour
}

func (r *Resolver) apiBase() string {
	if r != nil && r.APIBase != "" {
		return strings.TrimRight(r.APIBase, "/")
	}
	return "https://api.github.com"
}

func (r *Resolver) client() *http.Client {
	if r != nil && r.Client != nil {
		return r.Client
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (r *Resolver) cacheDir() string {
	if r != nil && r.CacheDir != "" {
		return r.CacheDir
	}
	return DefaultCacheDir()
}

func (r *Resolver) token() string {
	if r != nil {
		return r.Token
	}
	return ""
}

// Releases returns the most recent releases for a repository. stale is true
// when cached data is returned because GitHub could not be reached.
func (r *Resolver) Releases(ctx context.Context, owner, repo string) (releases []githubRelease, stale bool, err error) {
	cacheFile := filepath.Join(r.cacheDir(), "github-"+cacheKey(owner+"-"+repo)+".json")
	cached, _ := loadReleaseCache(cacheFile)
	now := r.now()
	if cached != nil && len(cached.Releases) > 0 && now.Sub(cached.FetchedAt) < r.ttl() {
		return cached.Releases, false, nil
	}

	endpoint := r.apiBase() + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/releases?per_page=30"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "upall-executables")
	if token := r.token(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cached != nil && cached.ETag != "" {
		req.Header.Set("If-None-Match", cached.ETag)
	}

	resp, err := r.client().Do(req)
	if err != nil {
		if cached != nil {
			return cached.Releases, true, nil
		}
		return nil, false, fmt.Errorf("fetch releases for %s/%s: %w", owner, repo, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var releases []githubRelease
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseBody)).Decode(&releases); err != nil {
			if cached != nil {
				return cached.Releases, true, nil
			}
			return nil, false, fmt.Errorf("parse releases for %s/%s: %w", owner, repo, err)
		}
		_ = saveReleaseCache(cacheFile, &releaseCache{
			FetchedAt: now,
			ETag:      resp.Header.Get("ETag"),
			Releases:  releases,
		})
		return releases, false, nil

	case http.StatusNotModified:
		if cached != nil {
			cached.FetchedAt = now
			_ = saveReleaseCache(cacheFile, cached)
			return cached.Releases, false, nil
		}
		return nil, false, fmt.Errorf("GitHub returned 304 for %s/%s without a cached response", owner, repo)

	case http.StatusForbidden, http.StatusTooManyRequests:
		msg := rateLimitMessage(resp, owner, repo)
		if cached != nil {
			return cached.Releases, true, nil
		}
		return nil, false, errors.New(msg)

	case http.StatusNotFound:
		return nil, false, fmt.Errorf("GitHub repository %s/%s was not found", owner, repo)

	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		if cached != nil {
			return cached.Releases, true, nil
		}
		return nil, false, fmt.Errorf("GitHub API %s/%s: %s: %s", owner, repo, resp.Status, strings.TrimSpace(string(body)))
	}
}

func rateLimitMessage(resp *http.Response, owner, repo string) string {
	reset := resp.Header.Get("X-RateLimit-Reset")
	if reset != "" {
		if sec, err := strconv.ParseInt(reset, 10, 64); err == nil {
			return fmt.Sprintf("GitHub API rate limit exceeded for %s/%s; resets at %s. Set UPALL_GITHUB_TOKEN or GH_TOKEN to raise the limit",
				owner, repo, time.Unix(sec, 0).Local().Format(time.RFC3339))
		}
	}
	return fmt.Sprintf("GitHub API rate limit exceeded for %s/%s. Set UPALL_GITHUB_TOKEN or GH_TOKEN to raise the limit", owner, repo)
}

func loadReleaseCache(path string) (*releaseCache, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c releaseCache
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func saveReleaseCache(path string, c *releaseCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func cacheKey(s string) string {
	replacer := strings.NewReplacer(
		"/", "-", `\`, "-", ":", "-", "..", "_", " ", "_",
	)
	return replacer.Replace(s)
}

// SplitRepo splits "owner/name" into its parts.
func SplitRepo(repo string) (string, string, error) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(repo), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid GitHub repository %q (want owner/name)", repo)
	}
	return parts[0], parts[1], nil
}

func chooseRelease(releases []githubRelease, entry *catalogEntry, includeBeta bool) (githubRelease, string, error) {
	for _, release := range releases {
		if release.Draft {
			continue
		}
		if release.Prerelease && !includeBeta {
			continue
		}
		version, ok := ParseTagVersion(release.TagName, entry.tagRE)
		if !ok {
			continue
		}
		return release, version, nil
	}
	if includeBeta {
		return githubRelease{}, "", fmt.Errorf("no releases matched tag pattern %q", entry.Source.TagPattern)
	}
	return githubRelease{}, "", fmt.Errorf("no stable releases matched tag pattern %q (use --include-beta to include prereleases)", entry.Source.TagPattern)
}

func selectAsset(entry *catalogEntry, release githubRelease) (githubAsset, AssetSpec, error) {
	return selectAssetFor(entry, release, PlatformLabel())
}

func selectAssetFor(entry *catalogEntry, release githubRelease, platform string) (githubAsset, AssetSpec, error) {
	compiled, ok := entry.assetFor(platform)
	if !ok {
		return githubAsset{}, AssetSpec{}, fmt.Errorf("no installer is defined for %s", platform)
	}
	var matches []githubAsset
	for _, asset := range release.Assets {
		if compiled.re.MatchString(asset.Name) {
			matches = append(matches, asset)
		}
	}
	switch len(matches) {
	case 0:
		return githubAsset{}, AssetSpec{}, fmt.Errorf("release %s has no asset matching %q", release.TagName, compiled.spec.Pattern)
	case 1:
		return matches[0], compiled.spec, nil
	default:
		names := make([]string, 0, len(matches))
		for _, m := range matches {
			names = append(names, m.Name)
		}
		sort.Strings(names)
		return githubAsset{}, AssetSpec{}, fmt.Errorf("release %s has ambiguous assets: %s", release.TagName, strings.Join(names, ", "))
	}
}

// digestSHA256 accepts GitHub's "sha256:<hex>" digest form.
func digestSHA256(digest string) (string, error) {
	digest = strings.TrimSpace(digest)
	if digest == "" {
		return "", nil
	}
	lower := strings.ToLower(digest)
	if !strings.HasPrefix(lower, "sha256:") {
		return "", fmt.Errorf("unsupported asset digest %q (want sha256:...)", digest)
	}
	hex := strings.TrimPrefix(lower, "sha256:")
	if len(hex) != 64 {
		return "", fmt.Errorf("invalid SHA-256 digest %q", digest)
	}
	return hex, nil
}

var wingetVersionRE = regexp.MustCompile(`(?im)^\s*Version:\s*([^\s]+)\s*$`)
var wingetVersionLineRE = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]*$`)

// WingetLatest asks winget for the newest available version of a package.
func WingetLatest(ctx context.Context, id string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	out, err := runner.Run(callCtx, "winget",
		"show", "--id", id, "--exact",
		"--accept-source-agreements", "--disable-interactivity")
	if err == nil {
		if v := parseWingetVersion(out); v != "" {
			return v, nil
		}
	}

	versions, versionsErr := runner.Run(callCtx, "winget",
		"show", "--id", id, "--exact", "--versions",
		"--accept-source-agreements", "--disable-interactivity")
	if versionsErr == nil {
		if v := parseWingetVersions(versions); v != "" {
			return v, nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("resolve winget package %s: %w", id, err)
	}
	if versionsErr != nil {
		return "", fmt.Errorf("resolve winget package %s: %w", id, versionsErr)
	}
	return "", fmt.Errorf("could not parse a version for winget package %s", id)
}

func parseWingetVersion(out string) string {
	m := wingetVersionRE.FindStringSubmatch(out)
	if len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func parseWingetVersions(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.ContainsAny(line, " \t") {
			continue
		}
		if wingetVersionLineRE.MatchString(line) {
			return line
		}
	}
	return ""
}
