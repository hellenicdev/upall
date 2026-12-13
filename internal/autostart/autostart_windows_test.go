//go:build windows

package autostart

import (
	"strings"
	"testing"
)

func TestQuoteWindows(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"--no-color", "--no-color"},
		{`C:\Tools\upall.exe`, `C:\Tools\upall.exe`},
		{`C:\Program Files\upall.exe`, `"C:\Program Files\upall.exe"`},
		{`a"b`, `"a\"b"`},
		{`a\`, `a\`},
		{`a\"b`, `"a\\\"b"`},
		{"", `""`},
	}
	for _, tt := range tests {
		if got := quoteWindows(tt.in); got != tt.want {
			t.Errorf("quoteWindows(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTaskXML(t *testing.T) {
	xml := taskXML(`C:\Program Files\upall.exe`, []string{"--no-color", "--only", "winget"}, `PC\alice`)
	for _, want := range []string{
		`<Command>C:\Program Files\upall.exe</Command>`,
		`<Arguments>--no-color --only winget</Arguments>`,
		`<UserId>PC\alice</UserId>`,
		`<Delay>PT2M</Delay>`,
		`<RunLevel>LeastPrivilege</RunLevel>`,
		"<LogonTrigger>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("taskXML() missing %q", want)
		}
	}
}

func TestTaskXMLBytesHasBOM(t *testing.T) {
	b := taskXMLBytes("x")
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xFE {
		t.Fatalf("taskXMLBytes() should start with a UTF-16LE BOM, got %v", b[:min(len(b), 4)])
	}
}
