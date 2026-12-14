package apps

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

//go:embed catalog.json
var catalogJSON []byte

// Catalog is the validated, compiled application catalog.
type Catalog struct {
	entries []*catalogEntry
	byID    map[string]*catalogEntry
}

// CatalogEntry is the on-disk shape of one application.
type CatalogEntry struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Backend      Backend              `json:"backend"`
	Winget       string               `json:"winget,omitempty"`
	Match        MatchRules           `json:"match"`
	Source       *SourceSpec          `json:"source,omitempty"`
	Assets       map[string]AssetSpec `json:"assets,omitempty"`
	Trust        *TrustSpec           `json:"trust,omitempty"`
	ProcessNames []string             `json:"processNames,omitempty"`
	Notes        string               `json:"notes,omitempty"`
}

// MatchRules are regular expressions applied case-insensitively when the
// pattern itself does not opt out.
type MatchRules struct {
	DisplayName     string `json:"displayName"`
	Publisher       string `json:"publisher,omitempty"`
	InstallLocation string `json:"installLocation,omitempty"`
}

// SourceSpec describes where releases come from.
type SourceSpec struct {
	Type       string `json:"type"`
	Repo       string `json:"repo"`
	TagPattern string `json:"tagPattern"`
}

// AssetSpec selects one file from a release for a platform.
type AssetSpec struct {
	Pattern    string   `json:"pattern"`
	Kind       string   `json:"kind"`
	SilentArgs []string `json:"silentArgs,omitempty"`
}

// TrustSpec controls verification of a downloaded installer.
type TrustSpec struct {
	RequireSignature bool   `json:"requireSignature"`
	RequireDigest    bool   `json:"requireDigest"`
	SignerContains   string `json:"signerContains,omitempty"`
}

type catalogEntry struct {
	CatalogEntry
	displayRE   *regexp.Regexp
	publisherRE *regexp.Regexp
	installRE   *regexp.Regexp
	tagRE       *regexp.Regexp
	assets      map[string]compiledAsset
}

type compiledAsset struct {
	spec AssetSpec
	re   *regexp.Regexp
}

var idRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// LoadCatalog parses and validates the embedded catalog.
func LoadCatalog() (*Catalog, error) {
	var raw struct {
		Apps []CatalogEntry `json:"apps"`
	}
	if err := json.Unmarshal(catalogJSON, &raw); err != nil {
		return nil, fmt.Errorf("parse embedded catalog: %w", err)
	}
	if len(raw.Apps) == 0 {
		return nil, fmt.Errorf("embedded catalog is empty")
	}

	cat := &Catalog{
		entries: make([]*catalogEntry, 0, len(raw.Apps)),
		byID:    make(map[string]*catalogEntry, len(raw.Apps)),
	}
	for _, app := range raw.Apps {
		entry, err := compileEntry(app)
		if err != nil {
			return nil, err
		}
		if _, exists := cat.byID[entry.ID]; exists {
			return nil, fmt.Errorf("catalog: duplicate application ID %q", entry.ID)
		}
		cat.entries = append(cat.entries, entry)
		cat.byID[entry.ID] = entry
	}
	return cat, nil
}

func compileEntry(app CatalogEntry) (*catalogEntry, error) {
	if !idRE.MatchString(app.ID) {
		return nil, fmt.Errorf("catalog: invalid application ID %q (want kebab-case)", app.ID)
	}
	if strings.TrimSpace(app.Name) == "" {
		return nil, fmt.Errorf("catalog: %s has no display name", app.ID)
	}
	if app.Match.DisplayName == "" {
		return nil, fmt.Errorf("catalog: %s has no displayName match rule", app.ID)
	}
	entry := &catalogEntry{CatalogEntry: app, assets: map[string]compiledAsset{}}
	var err error
	if entry.displayRE, err = regexp.Compile(app.Match.DisplayName); err != nil {
		return nil, fmt.Errorf("catalog: %s displayName: %w", app.ID, err)
	}
	if app.Match.Publisher != "" {
		if entry.publisherRE, err = regexp.Compile(app.Match.Publisher); err != nil {
			return nil, fmt.Errorf("catalog: %s publisher: %w", app.ID, err)
		}
	}
	if app.Match.InstallLocation != "" {
		if entry.installRE, err = regexp.Compile(app.Match.InstallLocation); err != nil {
			return nil, fmt.Errorf("catalog: %s installLocation: %w", app.ID, err)
		}
	}

	switch app.Backend {
	case BackendWinget:
		if strings.TrimSpace(app.Winget) == "" {
			return nil, fmt.Errorf("catalog: %s is winget-backed but has no winget ID", app.ID)
		}
	case BackendSelf:
		// No source required.
	case BackendDirect:
		if app.Source == nil {
			return nil, fmt.Errorf("catalog: %s is direct but has no source", app.ID)
		}
		if app.Source.Type != "githubRelease" {
			return nil, fmt.Errorf("catalog: %s has unsupported source type %q", app.ID, app.Source.Type)
		}
		if _, _, err := SplitRepo(app.Source.Repo); err != nil {
			return nil, fmt.Errorf("catalog: %s: %w", app.ID, err)
		}
		if app.Source.TagPattern == "" {
			return nil, fmt.Errorf("catalog: %s has no tagPattern", app.ID)
		}
		if entry.tagRE, err = regexp.Compile(app.Source.TagPattern); err != nil {
			return nil, fmt.Errorf("catalog: %s tagPattern: %w", app.ID, err)
		}
		if len(app.Assets) == 0 {
			return nil, fmt.Errorf("catalog: %s is direct but has no assets", app.ID)
		}
		for platform, spec := range app.Assets {
			if !platformRE.MatchString(platform) {
				return nil, fmt.Errorf("catalog: %s has invalid platform key %q", app.ID, platform)
			}
			switch spec.Kind {
			case "msi", "nsis", "inno":
			default:
				return nil, fmt.Errorf("catalog: %s asset %s has unsupported kind %q", app.ID, platform, spec.Kind)
			}
			re, err := regexp.Compile(spec.Pattern)
			if err != nil {
				return nil, fmt.Errorf("catalog: %s asset %s pattern: %w", app.ID, platform, err)
			}
			entry.assets[platform] = compiledAsset{spec: spec, re: re}
		}
	default:
		return nil, fmt.Errorf("catalog: %s has unsupported backend %q", app.ID, app.Backend)
	}
	return entry, nil
}

var platformRE = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)

// Entries returns a copy of the catalog entries for display.
func (c *Catalog) Entries() []CatalogEntry {
	if c == nil {
		return nil
	}
	out := make([]CatalogEntry, len(c.entries))
	for i, entry := range c.entries {
		out[i] = entry.CatalogEntry
	}
	return out
}

// IDs returns the catalog IDs in catalog order.
func (c *Catalog) IDs() []string {
	if c == nil {
		return nil
	}
	out := make([]string, len(c.entries))
	for i, entry := range c.entries {
		out[i] = entry.ID
	}
	return out
}

// Match returns the catalog entry for an installed application, or nil.
func (c *Catalog) Match(app InstalledApp) *catalogEntry {
	if c == nil {
		return nil
	}
	for _, entry := range c.entries {
		if entry.matches(app) {
			return entry
		}
	}
	return nil
}

func (e *catalogEntry) matches(app InstalledApp) bool {
	if app.Name == "" || !e.displayRE.MatchString(app.Name) {
		return false
	}
	if e.publisherRE != nil && !e.publisherRE.MatchString(app.Publisher) {
		return false
	}
	if e.installRE != nil && !e.installRE.MatchString(app.InstallLocation) {
		return false
	}
	return true
}

func (e *catalogEntry) assetFor(platform string) (compiledAsset, bool) {
	a, ok := e.assets[platform]
	return a, ok
}

// Has reports whether id is present in the catalog.
func (c *Catalog) Has(id string) bool {
	if c == nil {
		return false
	}
	_, ok := c.byID[id]
	return ok
}

// SortedIDs is used for deterministic catalog output.
func (c *Catalog) SortedIDs() []string {
	ids := c.IDs()
	sort.Strings(ids)
	return ids
}
