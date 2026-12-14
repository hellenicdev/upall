package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateExtraArgsRejectsSubcommands(t *testing.T) {
	for _, args := range [][]string{
		{"executables"},
		{"--no-color", "Executables"},
		{"autostart", "install"},
	} {
		if err := validateExtraArgs(args); err == nil {
			t.Errorf("validateExtraArgs(%v) should fail", args)
		}
	}
	for _, args := range [][]string{
		nil,
		{"--exclude", "winget"},
		{"--only", "brew", "--timeout", "10m"},
	} {
		if err := validateExtraArgs(args); err != nil {
			t.Errorf("validateExtraArgs(%v) = %v, want nil", args, err)
		}
	}
}

func TestCheckStablePathRejectsTemp(t *testing.T) {
	tmp := filepath.Join(os.TempDir(), "upall-test", "upall")
	if err := checkStablePath(tmp); err == nil {
		t.Fatalf("checkStablePath(%q) should reject temporary paths", tmp)
	}
}

func TestCheckStablePathRejectsResolvedTemp(t *testing.T) {
	resolved, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Skipf("cannot resolve temp dir: %v", err)
	}
	tmp := filepath.Join(resolved, "upall-test", "upall")
	if err := checkStablePath(tmp); err == nil {
		t.Fatalf("checkStablePath(%q) should reject temporary paths", tmp)
	}
}

func TestCheckStablePathAllowsStable(t *testing.T) {
	stable := filepath.Join(filepath.Dir(filepath.Clean(os.TempDir())), "upall-stable", "upall")
	if err := checkStablePath(stable); err != nil {
		t.Fatalf("checkStablePath(%q) = %v, want nil", stable, err)
	}
}

func TestXMLEscape(t *testing.T) {
	got := xmlEscape(`C:\Tools & "Stuff" <x>`)
	want := `C:\Tools &amp; &quot;Stuff&quot; &lt;x&gt;`
	if got != want {
		t.Fatalf("xmlEscape() = %q, want %q", got, want)
	}
}

func TestCommandLine(t *testing.T) {
	got := commandLine(`C:\Program Files\upall.exe`, []string{"--no-color", "--only", "winget"})
	want := `"C:\Program Files\upall.exe" --no-color --only winget`
	if got != want {
		t.Fatalf("commandLine() = %q, want %q", got, want)
	}
}

func TestPathWithDirs(t *testing.T) {
	t.Setenv("PATH", "/usr/bin"+string(os.PathListSeparator)+"/bin")
	got := pathWithDirs("/bin", "/opt/homebrew/bin", "")
	want := "/usr/bin" + string(os.PathListSeparator) + "/bin" + string(os.PathListSeparator) + "/opt/homebrew/bin"
	if got != want {
		t.Fatalf("pathWithDirs() = %q, want %q", got, want)
	}
}

func TestNameIsStable(t *testing.T) {
	if Name != "upall-autostart" {
		t.Fatalf("Name changed to %q; existing installs would leak", Name)
	}
	if !strings.Contains(Name, "upall") {
		t.Fatalf("Name %q should contain upall", Name)
	}
}
