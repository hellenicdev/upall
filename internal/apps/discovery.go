package apps

import (
	"os"
	"regexp"
	"strings"
)

// arpEntry is the raw view of one Uninstall registry key.
type arpEntry struct {
	DisplayName          string
	DisplayVersion       string
	Publisher            string
	InstallLocation      string
	DisplayIcon          string
	UninstallString      string
	QuietUninstallString string
	ParentKeyName        string
	ReleaseType          string
	SystemComponent      uint32
}

var nonAppPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^Microsoft Visual C\+\+`),
	regexp.MustCompile(`(?i)^Microsoft Visual C\+\+ v\d`),
	regexp.MustCompile(`(?i)^Windows SDK`),
	regexp.MustCompile(`(?i)^Windows Software Development Kit`),
	regexp.MustCompile(`(?i)^Windows Desktop Extension SDK`),
	regexp.MustCompile(`(?i)^Windows Mobile Extension SDK`),
	regexp.MustCompile(`(?i)^Windows IoT Extension SDK`),
	regexp.MustCompile(`(?i)^Windows Team Extension SDK`),
	regexp.MustCompile(`(?i)^Windows SDK AddOn`),
	regexp.MustCompile(`(?i)^Universal CRT`),
	regexp.MustCompile(`(?i)^Application Verifier`),
	regexp.MustCompile(`(?i)^Windows App Certification Kit`),
	regexp.MustCompile(`(?i)^MSI Development Tools`),
	regexp.MustCompile(`(?i)^DiagnosticsHub`),
	regexp.MustCompile(`(?i)^WinRT Intellisense`),
	regexp.MustCompile(`(?i)^Kits Configuration Installer`),
	regexp.MustCompile(`(?i)^SDK ARM64`),
	regexp.MustCompile(`(?i)^vs_`),
	regexp.MustCompile(`(?i)^Visual Studio Build Tools`),
	regexp.MustCompile(`(?i)^Microsoft Visual Studio Setup`),
	regexp.MustCompile(`(?i)^Microsoft Visual Studio Installer`),
	regexp.MustCompile(`(?i)^Microsoft Visual Studio Build Tools`),
	regexp.MustCompile(`(?i)^Office 16 Click-to-Run`),
	regexp.MustCompile(`(?i)Add-in for Microsoft Office`),
	regexp.MustCompile(`(?i)^Microsoft Edge WebView2 Runtime`),
	regexp.MustCompile(`(?i)^Microsoft Windows Application Compatibility Fix Database`),
	regexp.MustCompile(`(?i)^Python 3\..* (Add to Path|Core Interpreter|Development Libraries|Documentation|Executables|pip Bootstrap|Standard Library|Test Suite)$`),
	regexp.MustCompile(`(?i)^FFmpeg .* for Audacity`),
	regexp.MustCompile(`(?i)^Rustup:`),
	regexp.MustCompile(`(?i)redistributable`),
	regexp.MustCompile(`(?i)^vcpp_crt\.redist`),
	regexp.MustCompile(`(?i)^WinAppDeploy`),
}

var updateNamePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^Update for `),
	regexp.MustCompile(`(?i)^Security Update for `),
	regexp.MustCompile(`(?i)^Hotfix for `),
	regexp.MustCompile(`(?i)^KB\d+`),
}

// exclusionReason returns a short reason when an ARP record is not a
// stand-alone GUI application we should consider.
func exclusionReason(e arpEntry) string {
	name := strings.TrimSpace(e.DisplayName)
	if name == "" {
		return "no display name"
	}
	if e.SystemComponent != 0 {
		return "system component"
	}
	if strings.TrimSpace(e.ParentKeyName) != "" {
		return "patch"
	}
	rt := strings.ToLower(strings.TrimSpace(e.ReleaseType))
	for _, bad := range []string{"update", "hotfix", "security update", "service pack"} {
		if strings.Contains(rt, bad) {
			return "update"
		}
	}
	for _, re := range updateNamePatterns {
		if re.MatchString(name) {
			return "update"
		}
	}
	for _, re := range nonAppPatterns {
		if re.MatchString(name) {
			return "component or runtime"
		}
	}
	return ""
}

// detectScope infers whether an application is installed for one user or for
// every user. It deliberately returns unknown when the evidence is not clear.
func detectScope(hint string) Scope {
	h := strings.ToLower(expandEnv(hint))
	switch {
	case strings.Contains(h, `\appdata\local\`), strings.Contains(h, `\appdata\roaming\`):
		return ScopeUser
	case strings.Contains(h, `\users\`) && !strings.Contains(h, `\users\public\`):
		return ScopeUser
	case strings.Contains(h, `\program files`), strings.Contains(h, `\programdata\`),
		strings.Contains(h, `\windows\`):
		return ScopeMachine
	default:
		return ScopeUnknown
	}
}

// detectManager recognizes package managers and game launchers from install
// metadata. It is best effort by design; an empty result is not a claim that
// no manager owns the app.
func detectManager(hint string) string {
	h := strings.ToLower(expandEnv(hint))
	switch {
	case strings.Contains(h, `\windowsapps\`):
		return "msstore"
	case strings.Contains(h, `\scoop\`):
		return "scoop"
	case strings.Contains(h, `\chocolatey\`):
		return "choco"
	case strings.Contains(h, `\microsoft\winget\packages\`):
		return "winget"
	case strings.Contains(h, `\steamapps\`):
		return "steam"
	case strings.Contains(h, `\epic games\`):
		return "epic"
	case strings.Contains(h, `\gog galaxy\`):
		return "gog"
	case strings.Contains(h, `\battle.net\`):
		return "battle.net"
	case strings.Contains(h, `\ubisoft\`):
		return "ubisoft"
	default:
		return ""
	}
}

var envVarRE = regexp.MustCompile(`%([^%]+)%`)

func expandEnv(s string) string {
	s = envVarRE.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.Trim(m, "%")
		if v := os.Getenv(name); v != "" {
			return v
		}
		return m
	})
	return os.ExpandEnv(s)
}

// cleanWindowsPath strips surrounding quotes, icon indexes, and whitespace.
func cleanWindowsPath(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.Trim(s, `"`)
	if i := strings.Index(s, `",`); i >= 0 {
		s = s[:i]
	} else if i := strings.LastIndex(s, ","); i > 0 && !strings.Contains(s[i:], `\`) {
		s = s[:i]
	}
	return strings.TrimSpace(strings.Trim(s, `"`))
}

// installerKindHint guesses how the installed copy was packaged from its
// uninstall command. It is only a hint; the catalog's update installer may use
// a different technology.
func installerKindHint(app InstalledApp) string {
	s := strings.ToLower(app.UninstallString)
	switch {
	case strings.Contains(s, "msiexec"):
		return "msi"
	case strings.Contains(s, "uninstall.exe"):
		return "nsis"
	case strings.Contains(s, "unins"):
		return "inno"
	default:
		return ""
	}
}

func dedupeApps(apps []InstalledApp) []InstalledApp {
	seen := make(map[string]bool, len(apps))
	out := make([]InstalledApp, 0, len(apps))
	for _, app := range apps {
		key := strings.ToLower(app.Name) + "\x00" +
			strings.ToLower(app.Version) + "\x00" +
			strings.ToLower(app.InstallLocation)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, app)
	}
	return out
}
