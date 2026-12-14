//go:build windows

package apps

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/hellenicdev/upall/internal/runner"
)

// Supported reports whether the current platform has a discovery backend.
func Supported() bool { return true }

// UnsupportedReason is empty on Windows.
func UnsupportedReason() string { return "" }

// Discover enumerates stand-alone applications from the Windows uninstall
// registry keys. It is deliberately limited to known registry locations; it
// never scans disks.
func Discover() ([]InstalledApp, error) {
	type root struct {
		key   registry.Key
		path  string
		label string
	}
	roots := []root{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, `HKLM`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`, `HKLM\WOW6432Node`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, `HKCU`},
		{registry.CURRENT_USER, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`, `HKCU\WOW6432Node`},
	}

	var apps []InstalledApp
	var firstErr error
	opened := 0
	for _, rt := range roots {
		key, err := registry.OpenKey(rt.key, rt.path, registry.READ)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		opened++
		names, err := key.ReadSubKeyNames(-1)
		key.Close()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, name := range names {
			sub, err := registry.OpenKey(rt.key, rt.path+`\`+name, registry.READ)
			if err != nil {
				continue
			}
			entry := arpEntry{
				DisplayName:          readString(sub, "DisplayName"),
				DisplayVersion:       readString(sub, "DisplayVersion"),
				Publisher:            readString(sub, "Publisher"),
				InstallLocation:      readString(sub, "InstallLocation"),
				DisplayIcon:          readString(sub, "DisplayIcon"),
				UninstallString:      readString(sub, "UninstallString"),
				QuietUninstallString: readString(sub, "QuietUninstallString"),
				ParentKeyName:        readString(sub, "ParentKeyName"),
				ReleaseType:          readString(sub, "ReleaseType"),
				SystemComponent:      readDWORD(sub, "SystemComponent"),
			}
			sub.Close()
			if exclusionReason(entry) != "" {
				continue
			}
			apps = append(apps, toInstalledApp(entry, rt.label+`\`+rt.path+`\`+name))
		}
	}
	if opened == 0 && firstErr != nil {
		return nil, fmt.Errorf("read uninstall registry: %w", firstErr)
	}
	apps = dedupeApps(apps)
	sort.Slice(apps, func(i, j int) bool {
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})
	return apps, nil
}

func readString(key registry.Key, name string) string {
	value, _, err := key.GetStringValue(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

func readDWORD(key registry.Key, name string) uint32 {
	value, _, err := key.GetIntegerValue(name)
	if err != nil {
		return 0
	}
	return uint32(value)
}

func toInstalledApp(entry arpEntry, registryPath string) InstalledApp {
	app := InstalledApp{
		Name:                 strings.TrimSpace(entry.DisplayName),
		Version:              strings.TrimSpace(entry.DisplayVersion),
		Publisher:            strings.TrimSpace(entry.Publisher),
		InstallLocation:      cleanWindowsPath(entry.InstallLocation),
		DisplayIcon:          cleanWindowsPath(entry.DisplayIcon),
		UninstallString:      strings.TrimSpace(entry.UninstallString),
		QuietUninstallString: strings.TrimSpace(entry.QuietUninstallString),
		RegistryPath:         registryPath,
	}
	if app.InstallLocation == "" {
		if app.DisplayIcon != "" {
			app.InstallLocation = filepath.Dir(app.DisplayIcon)
		} else if uninstall := cleanWindowsPath(app.UninstallString); uninstall != "" {
			app.InstallLocation = filepath.Dir(uninstall)
		}
	}
	hint := strings.Join([]string{app.InstallLocation, app.DisplayIcon, app.UninstallString}, " ")
	app.Scope = detectScope(hint)
	app.ManagedBy = detectManager(hint)
	return app
}

func isElevated() bool {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	return token.IsElevated()
}

func runningImageNames(ctx context.Context) (map[string]bool, error) {
	out, err := runner.Run(ctx, "tasklist.exe", "/FO", "CSV", "/NH")
	if err != nil {
		return nil, err
	}
	return parseImageNames(out)
}

func verifyAuthenticode(ctx context.Context, path string) (Signature, error) {
	script := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$sig = Get-AuthenticodeSignature -LiteralPath '%s'
if ($null -eq $sig) { throw 'Get-AuthenticodeSignature returned nothing' }
$subject = ''
$thumb = ''
if ($sig.SignerCertificate) {
  $subject = [string]$sig.SignerCertificate.Subject
  $thumb = [string]$sig.SignerCertificate.Thumbprint
}
[pscustomobject]@{ Status = [string]$sig.Status; Subject = $subject; Thumbprint = $thumb } | ConvertTo-Json -Compress`, psQuote(path))

	shell := "powershell.exe"
	if !runner.LookPath(shell) {
		shell = "pwsh.exe"
		if !runner.LookPath(shell) {
			return Signature{}, errors.New("PowerShell is required to verify installer signatures")
		}
	}
	out, err := runner.Run(ctx, shell,
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", script)
	if err != nil {
		return Signature{}, err
	}
	return parseSignatureJSON(out)
}

func runInstaller(ctx context.Context, p Plan, path string) (string, bool, error) {
	switch strings.ToLower(p.Asset.Kind) {
	case "msi":
		args := []string{"/i", path, "/qn", "/norestart", "/l*v", path + ".install.log"}
		if len(p.Asset.SilentArgs) > 0 {
			args = append([]string{"/i", path}, p.Asset.SilentArgs...)
		}
		out, err := runner.Run(ctx, "msiexec.exe", args...)
		return classifyInstaller(err, out)

	case "nsis":
		args := p.Asset.SilentArgs
		if len(args) == 0 {
			args = []string{"/S"}
		}
		out, err := runner.Run(ctx, path, args...)
		return classifyInstaller(err, out)

	case "inno":
		args := p.Asset.SilentArgs
		if len(args) == 0 {
			args = []string{"/VERYSILENT", "/NORESTART", "/SUPPRESSMSGBOXES"}
		}
		out, err := runner.Run(ctx, path, args...)
		return classifyInstaller(err, out)

	default:
		return "", false, fmt.Errorf("unsupported installer kind %q", p.Asset.Kind)
	}
}
