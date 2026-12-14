package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0.1", "1.0", 1},
		{"1.0", "1.0.0", 0},
		{"2.5.30", "2.5.3", 1},
		{"2.5.3", "2.5.30", -1},
		{"v8.9.9.1", "8.9.9", 1},
		{"4.0.2", "3.7.9", 1},
		{"1.0.0-beta", "1.0.0", -1},
		{"1.0.0", "1.0.0-beta", 1},
		{"2026.1", "2025.3", 1},
		{"", "1.0", -1},
		{"1.0", "", 1},
		{"", "", 0},
		{"Notepad++ 8.9.9", "8.9.9", 0},
	}
	for _, tc := range tests {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseTagVersion(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	audacity := cat.byID["audacity"]
	tests := []struct {
		entry *catalogEntry
		tag   string
		want  string
		ok    bool
	}{
		{audacity, "Audacity-4.0.2", "4.0.2", true},
		{audacity, "v4.0.2", "", false},
		{cat.byID["notepad-plus-plus"], "v8.9.9.1", "8.9.9.1", true},
		{cat.byID["obs-studio"], "31.1.2", "31.1.2", true},
		{cat.byID["obs-studio"], "OBS-Studio-31.1.2", "", false},
	}
	for _, tc := range tests {
		got, ok := ParseTagVersion(tc.tag, tc.entry.tagRE)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseTagVersion(%q) = %q, %v; want %q, %v", tc.tag, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCatalogLoadAndMatch(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if len(cat.IDs()) < 10 {
		t.Fatalf("catalog has only %d entries", len(cat.IDs()))
	}
	for _, id := range cat.IDs() {
		if !idRE.MatchString(id) {
			t.Errorf("catalog ID %q is not kebab-case", id)
		}
	}

	tests := []struct {
		name string
		app  InstalledApp
		want string
	}{
		{"audacity", InstalledApp{Name: "Audacity 4.0.2", Publisher: "Audacity Team"}, "audacity"},
		{"notepad++", InstalledApp{Name: "Notepad++ (64-bit x64)", Publisher: "Notepad++ Team"}, "notepad-plus-plus"},
		{"obs", InstalledApp{Name: "OBS Studio", Publisher: "OBS Project"}, "obs-studio"},
		{"orca", InstalledApp{Name: "OrcaSlicer", Publisher: "SoftFever"}, "orca-slicer"},
		{"seven zip", InstalledApp{Name: "7-Zip 24.09 (x64)"}, "7zip"},
		{"wrong publisher", InstalledApp{Name: "Audacity", Publisher: "Somebody Else"}, ""},
		{"prefix only", InstalledApp{Name: "Audacity Plugin Pack", Publisher: "Audacity Team"}, "audacity"},
		{"unrelated", InstalledApp{Name: "Microsoft Edge", Publisher: "Microsoft"}, ""},
	}
	for _, tc := range tests {
		entry := cat.Match(tc.app)
		got := ""
		if entry != nil {
			got = entry.ID
		}
		if got != tc.want {
			t.Errorf("%s: Match(%q) = %q, want %q", tc.name, tc.app.Name, got, tc.want)
		}
	}
}

func TestSelectAsset(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	entry := cat.byID["audacity"]
	release := githubRelease{
		TagName: "Audacity-4.0.2",
		Assets: []githubAsset{
			{Name: "audacity-win-4.0.2-x86_64.msi", BrowserDownloadURL: "https://example/amd64.msi"},
			{Name: "audacity-win-4.0.2-arm64.msi", BrowserDownloadURL: "https://example/arm64.msi"},
			{Name: "audacity-win-4.0.2-x86_64.zip"},
			{Name: "audacity-linux-4.0.2-x86_64.AppImage"},
		},
	}
	asset, spec, err := selectAssetFor(entry, release, "windows-amd64")
	if err != nil {
		t.Fatalf("selectAssetFor: %v", err)
	}
	if asset.Name != "audacity-win-4.0.2-x86_64.msi" || spec.Kind != "msi" {
		t.Fatalf("got %q (%s), want the amd64 MSI", asset.Name, spec.Kind)
	}

	if _, _, err := selectAssetFor(entry, release, "windows-arm64"); err != nil {
		t.Fatalf("arm64: %v", err)
	}
	if _, _, err := selectAssetFor(entry, release, "linux-amd64"); err == nil {
		t.Fatal("expected an error for a platform without a catalog asset")
	}

	ambiguous := release
	ambiguous.Assets = append(ambiguous.Assets, githubAsset{Name: "audacity-win-4.0.2-x86_64.msi"})
	if _, _, err := selectAssetFor(entry, ambiguous, "windows-amd64"); err == nil ||
		!strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguous asset error, got %v", err)
	}

	missing := githubRelease{TagName: "Audacity-4.0.2"}
	if _, _, err := selectAssetFor(entry, missing, "windows-amd64"); err == nil ||
		!strings.Contains(err.Error(), "no asset") {
		t.Fatalf("expected missing asset error, got %v", err)
	}
}

func TestSelectAssetPrereleaseNames(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id       string
		platform string
		asset    string
	}{
		{"audacity", "windows-amd64", "audacity-win-4.1.0-beta.1-x86_64.msi"},
		{"audacity", "windows-arm64", "audacity-win-4.1.0-beta.1-arm64.msi"},
		{"notepad-plus-plus", "windows-amd64", "npp.8.10.0-rc.Installer.x64.exe"},
		{"obs-studio", "windows-amd64", "OBS-Studio-34.0.0-rc1-Windows-x64-Installer.exe"},
	}
	for _, tc := range tests {
		release := githubRelease{TagName: "test", Assets: []githubAsset{
			{Name: tc.asset},
			{Name: tc.asset + ".sig"},
			{Name: "checksums.txt"},
		}}
		got, _, err := selectAssetFor(cat.byID[tc.id], release, tc.platform)
		if err != nil {
			t.Errorf("%s/%s: %v", tc.id, tc.platform, err)
			continue
		}
		if got.Name != tc.asset {
			t.Errorf("%s/%s: selected %q, want %q", tc.id, tc.platform, got.Name, tc.asset)
		}
	}
}

func TestDigestSHA256(t *testing.T) {
	good := strings.Repeat("a", 64)
	got, err := digestSHA256("sha256:" + strings.ToUpper(good))
	if err != nil {
		t.Fatal(err)
	}
	if got != good {
		t.Fatalf("digest = %q, want %q", got, good)
	}
	if got, err := digestSHA256(""); err != nil || got != "" {
		t.Fatalf("empty digest = %q, %v", got, err)
	}
	for _, bad := range []string{"sha512:" + good, "sha256:xyz", "sha256:" + good[:63]} {
		if _, err := digestSHA256(bad); err == nil {
			t.Errorf("digestSHA256(%q) succeeded, want error", bad)
		}
	}
}

func TestParseWingetOutput(t *testing.T) {
	show := "Found VLC media player [VideoLAN.VLC]\r\nVersion: 3.0.24\r\nInstaller:\r\n  Version: 3.0.24\r\n"
	if got := parseWingetVersion(show); got != "3.0.24" {
		t.Errorf("parseWingetVersion = %q", got)
	}
	versions := "\ufeffFound VLC media player [VideoLAN.VLC]\nVersion\n--------\n3.0.24\n3.0.23\n"
	if got := parseWingetVersions(versions); got != "3.0.24" {
		t.Errorf("parseWingetVersions = %q", got)
	}
	if got := parseWingetVersions("No package found"); got != "" {
		t.Errorf("parseWingetVersions(no output) = %q", got)
	}
}

func TestParseImageNames(t *testing.T) {
	out := "\"System Idle Process\",\"0\",\"Services\",\"0\",\"8 K\"\r\n\"audacity.exe\",\"1234\",\"Console\",\"1\",\"100,000 K\"\r\n\"notepad++.exe\",\"5678\",\"Console\",\"1\",\"50,000 K\"\r\n"
	names, err := parseImageNames(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"audacity.exe", "notepad++.exe", "system idle process"} {
		if !names[want] {
			t.Errorf("expected %q in %v", want, names)
		}
	}
}

func TestParseSignatureJSON(t *testing.T) {
	out := "noise\n{\"Status\":\"Valid\",\"Subject\":\"CN=MUSECY SM LTD, O=MUSECY SM LTD\",\"Thumbprint\":\"ABC\"}\n"
	sig, err := parseSignatureJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	if !sig.Valid || sig.Status != "Valid" || !strings.Contains(sig.Subject, "MUSECY") {
		t.Fatalf("unexpected signature: %+v", sig)
	}
	if _, err := parseSignatureJSON("no json here"); err == nil {
		t.Fatal("expected an error without JSON")
	}
}

func TestAllowedDownloadHost(t *testing.T) {
	for _, host := range []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"} {
		if !allowedDownloadHost(host) {
			t.Errorf("expected %q to be allowed", host)
		}
	}
	for _, host := range []string{"evil.com", "github.com.evil.com", "githubusercontent.com"} {
		if allowedDownloadHost(host) {
			t.Errorf("expected %q to be rejected", host)
		}
	}
}

func TestDedupeApps(t *testing.T) {
	apps := []InstalledApp{
		{Name: "Audacity", Version: "3.7.9", InstallLocation: `C:\Program Files\Audacity`},
		{Name: "audacity", Version: "3.7.9", InstallLocation: `C:\PROGRAM FILES\Audacity`},
		{Name: "Audacity", Version: "4.0.0", InstallLocation: `C:\Program Files\Audacity`},
	}
	if got := dedupeApps(apps); len(got) != 2 {
		t.Fatalf("dedupeApps returned %d entries, want 2", len(got))
	}
}

func TestInstallerKindHint(t *testing.T) {
	tests := []struct {
		uninstall string
		want      string
	}{
		{`MsiExec.exe /X{1234}`, "msi"},
		{`"C:\Program Files\Audacity\unins000.exe"`, "inno"},
		{`"C:\Program Files\Notepad++\uninstall.exe"`, "nsis"},
		{`"C:\Program Files\OBS Studio\uninstall.exe"`, "nsis"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := installerKindHint(InstalledApp{UninstallString: tc.uninstall}); got != tc.want {
			t.Errorf("installerKindHint(%q) = %q, want %q", tc.uninstall, got, tc.want)
		}
	}
}

func TestExclusionReason(t *testing.T) {
	if reason := exclusionReason(arpEntry{DisplayName: "Audacity", SystemComponent: 1}); reason == "" {
		t.Error("system component should be excluded")
	}
	if reason := exclusionReason(arpEntry{DisplayName: "Update for Audacity"}); reason == "" {
		t.Error("update should be excluded")
	}
	if reason := exclusionReason(arpEntry{DisplayName: "Audacity"}); reason != "" {
		t.Errorf("Audacity should be accepted, got %q", reason)
	}
}

func TestMajorVersion(t *testing.T) {
	tests := []struct {
		in   string
		want int
		ok   bool
	}{
		{"3.7.9", 3, true},
		{"v8.9.9.1", 8, true},
		{"2026.1", 2026, true},
		{"Notepad++ 8.9.9", 8, true},
		{"", 0, false},
		{"beta", 0, false},
	}
	for _, tc := range tests {
		got, ok := majorVersion(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("majorVersion(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSetComparison(t *testing.T) {
	update := Plan{InstalledVersion: "3.7.9", LatestVersion: "4.0.2"}
	setComparison(&update)
	if update.Status != StatusUpdate || !update.Actionable {
		t.Fatalf("expected an available update, got %+v", update)
	}
	if !strings.Contains(update.Warning, "major version") {
		t.Errorf("expected a major version warning, got %q", update.Warning)
	}

	minor := Plan{InstalledVersion: "3.7.9", LatestVersion: "3.7.10"}
	setComparison(&minor)
	if minor.Status != StatusUpdate || minor.Warning != "" {
		t.Errorf("minor update = %+v", minor)
	}

	current := Plan{InstalledVersion: "3.7.9", LatestVersion: "3.7.9"}
	setComparison(&current)
	if current.Status != StatusCurrent || current.Actionable {
		t.Errorf("current = %+v", current)
	}

	newer := Plan{InstalledVersion: "4.0.2", LatestVersion: "3.7.9"}
	setComparison(&newer)
	if newer.Status != StatusSkipped || newer.Actionable {
		t.Errorf("downgrade should be skipped: %+v", newer)
	}

	unknown := Plan{InstalledVersion: "3.7.9", LatestVersion: "-"}
	setComparison(&unknown)
	if unknown.Status != StatusUnsupported {
		t.Errorf("unknown latest = %+v", unknown)
	}
}

func TestBuildPlansSelfUpdaterAndUnknown(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	installed := []InstalledApp{
		{Name: "GitHub Desktop", Publisher: "GitHub", Version: "4.0.0"},
		{Name: "Some Random Tool", Version: "1.2.3"},
	}
	opts := Options{IncludeUnknown: true}
	plans := BuildPlans(context.Background(), cat, installed, opts)
	if len(plans) != 2 {
		t.Fatalf("BuildPlans returned %d plans, want 2: %+v", len(plans), plans)
	}
	byID := map[string]Plan{}
	for _, p := range plans {
		byID[p.ID] = p
	}
	if p := byID["github-desktop"]; p.Status != StatusSelf || p.Actionable {
		t.Errorf("github-desktop plan = %+v", p)
	}
	unknown, ok := byID[""]
	if !ok || !unknown.Unknown || unknown.Status != StatusUnsupported {
		t.Errorf("expected an unsupported unknown entry, got %+v", unknown)
	}

	filtered := BuildPlans(context.Background(), cat, installed, Options{
		Only:    map[string]bool{"github-desktop": true},
		Exclude: map[string]bool{"android-studio": true},
	})
	if len(filtered) != 1 || filtered[0].ID != "github-desktop" {
		t.Fatalf("Only/Exclude filtering failed: %+v", filtered)
	}
}

func TestParseReleaseCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.json")
	want := &releaseCache{
		FetchedAt: time.Now().UTC().Truncate(time.Second),
		ETag:      `"abc"`,
		Releases:  []githubRelease{{TagName: "v1.0.0", Assets: []githubAsset{{Name: "a.msi"}}}},
	}
	if err := saveReleaseCache(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadReleaseCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ETag != want.ETag || len(got.Releases) != 1 || got.Releases[0].TagName != "v1.0.0" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestResolverUsesCacheAndFallsBackWhenOffline(t *testing.T) {
	dir := t.TempDir()
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
				t.Errorf("Authorization = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"etag-1"`)
			fmt.Fprint(w, `[{"tag_name":"v1.2.3","assets":[]},{"tag_name":"v1.2.4-beta.1","prerelease":true}]`)
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newResolver := func(t time.Time) *Resolver {
		return &Resolver{
			Client:   server.Client(),
			APIBase:  server.URL,
			CacheDir: dir,
			TTL:      time.Hour,
			Now:      func() time.Time { return t },
			Token:    "test-token",
		}
	}

	releases, stale, err := newResolver(now).Releases(context.Background(), "owner", "repo")
	if err != nil || stale || len(releases) != 2 {
		t.Fatalf("first fetch: %v stale=%v len=%d", err, stale, len(releases))
	}

	// Within the TTL the cache is used without another request.
	releases, stale, err = newResolver(now.Add(30*time.Minute)).Releases(context.Background(), "owner", "repo")
	if err != nil || stale || len(releases) != 2 {
		t.Fatalf("cached fetch: %v stale=%v len=%d", err, stale, len(releases))
	}
	if calls != 1 {
		t.Fatalf("server was called %d times, want 1", calls)
	}

	// After the TTL, a failing server must yield the stale cache.
	releases, stale, err = newResolver(now.Add(2*time.Hour)).Releases(context.Background(), "owner", "repo")
	if err != nil {
		t.Fatalf("stale fetch: %v", err)
	}
	if !stale || len(releases) != 2 {
		t.Fatalf("expected stale cached releases, got stale=%v len=%d", stale, len(releases))
	}
}

func TestResolverHonorsNotModified(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cache := &releaseCache{
		FetchedAt: now.Add(-2 * time.Hour),
		ETag:      `"etag-1"`,
		Releases:  []githubRelease{{TagName: "v1.0.0"}},
	}
	if err := saveReleaseCache(filepath.Join(dir, "github-owner-repo.json"), cache); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("If-None-Match"); got != `"etag-1"` {
			t.Errorf("If-None-Match = %q", got)
		}
		w.WriteHeader(http.StatusNotModified)
	}))
	defer server.Close()

	r := &Resolver{
		Client:   server.Client(),
		APIBase:  server.URL,
		CacheDir: dir,
		TTL:      time.Hour,
		Now:      func() time.Time { return now },
	}
	releases, stale, err := r.Releases(context.Background(), "owner", "repo")
	if err != nil || stale || len(releases) != 1 {
		t.Fatalf("304 fetch: %v stale=%v len=%d", err, stale, len(releases))
	}
	updated, err := loadReleaseCache(filepath.Join(dir, "github-owner-repo.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !updated.FetchedAt.Equal(now) {
		t.Fatalf("cache timestamp = %v, want %v", updated.FetchedAt, now)
	}
}

func TestWingetVersionParsingHandlesBOM(t *testing.T) {
	// winget occasionally writes a BOM on Windows PowerShell hosts.
	out := "\ufeffVersion\n--------\n1.2.3\n"
	if got := parseWingetVersions(out); got != "1.2.3" {
		t.Fatalf("parseWingetVersions = %q", got)
	}
}

func TestDownloadAssetVerifiesAndReuses(t *testing.T) {
	payload := []byte("installer bytes")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	var hits int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(payload)
	}))
	defer server.Close()

	oldHosts := allowedDownloadHosts
	allowedDownloadHosts = append(append([]string(nil), oldHosts...), "127.0.0.1")
	defer func() { allowedDownloadHosts = oldHosts }()
	oldClient := downloadClient
	downloadClient = server.Client()
	downloadClient.CheckRedirect = oldClient.CheckRedirect
	defer func() { downloadClient = oldClient }()

	opts := Options{CacheDir: t.TempDir()}
	p := Plan{
		ID: "test-app",
		Asset: Asset{
			Name:   "installer.msi",
			URL:    server.URL + "/installer.msi",
			Digest: digest,
			Size:   int64(len(payload)),
		},
	}

	path, got, err := downloadAsset(context.Background(), p, opts)
	if err != nil {
		t.Fatalf("downloadAsset: %v", err)
	}
	if got != digest {
		t.Fatalf("hash = %q, want %q", got, digest)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(payload) {
		t.Fatalf("downloaded file mismatch: %v", err)
	}

	// A second call reuses the verified file instead of downloading again.
	if _, _, err := downloadAsset(context.Background(), p, opts); err != nil {
		t.Fatalf("cached downloadAsset: %v", err)
	}
	if hits != 1 {
		t.Fatalf("server was hit %d times, want 1", hits)
	}

	// A stale cached file is replaced, not trusted.
	if err := os.WriteFile(path, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, got, err := downloadAsset(context.Background(), p, opts); err != nil || got != digest {
		t.Fatalf("redownload after tamper = %q, %v", got, err)
	}
	if hits != 2 {
		t.Fatalf("server was hit %d times, want 2", hits)
	}

	// Non-HTTPS and unexpected hosts are refused before any download.
	bad := p
	bad.Asset.URL = "http://example.com/installer.msi"
	if _, _, err := downloadAsset(context.Background(), bad, opts); err == nil {
		t.Fatal("expected an error for a non-HTTPS URL")
	}
	bad.Asset.URL = "https://evil.example/installer.msi"
	if _, _, err := downloadAsset(context.Background(), bad, opts); err == nil {
		t.Fatal("expected an error for an unexpected host")
	}
}

func TestDownloadAssetRejectsOversizeName(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("x"))
	}))
	defer server.Close()
	oldHosts := allowedDownloadHosts
	allowedDownloadHosts = append(append([]string(nil), oldHosts...), "127.0.0.1")
	defer func() { allowedDownloadHosts = oldHosts }()

	p := Plan{ID: "x", Asset: Asset{Name: `..\evil.exe`, URL: server.URL + "/x"}}
	if _, _, err := downloadAsset(context.Background(), p, Options{CacheDir: t.TempDir()}); err == nil {
		t.Fatal("expected an unsafe name to be rejected")
	}
}

func TestLoadCatalogRejectsBadEntries(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"apps": []map[string]any{{
			"id":      "Bad ID",
			"name":    "Bad",
			"backend": "winget",
			"winget":  "Bad.Bad",
			"match":   map[string]string{"displayName": "Bad"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Apps []CatalogEntry `json:"apps"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, err := compileEntry(parsed.Apps[0]); err == nil {
		t.Fatal("expected an invalid ID to be rejected")
	}
}

func TestMain(m *testing.M) {
	// Keep tests offline: no test may inherit a real GitHub token.
	os.Unsetenv("UPALL_GITHUB_TOKEN")
	os.Unsetenv("GH_TOKEN")
	os.Exit(m.Run())
}
