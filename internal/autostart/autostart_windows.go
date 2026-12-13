//go:build windows

package autostart

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/hellenicdev/upall/internal/runner"
)

const (
	taskName       = Name
	runKeyPath     = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName   = Name
	installTimeout = 60 * time.Second
)

func install(exe string, args []string) (Status, error) {
	domain := strings.TrimSpace(os.Getenv("USERDOMAIN"))
	user := strings.TrimSpace(os.Getenv("USERNAME"))
	if domain == "" || user == "" {
		// Task Scheduler needs a user identity; the Run key does not.
		if err := addRunValue(exe, args); err != nil {
			return Status{}, err
		}
		return Status{
			Installed: true,
			Backend:   "HKCU Run key",
			Detail:    commandLine(exe, args),
		}, nil
	}

	if err := createTask(exe, args, domain+`\`+user); err != nil {
		// Non-elevated accounts can be denied Task Scheduler writes on some
		// machines. The per-user Run key is an equivalent logon trigger.
		if fallbackErr := addRunValue(exe, args); fallbackErr != nil {
			return Status{}, fmt.Errorf("task scheduler: %v; run key fallback: %w", err, fallbackErr)
		}
		return Status{
			Installed: true,
			Backend:   "HKCU Run key (Task Scheduler unavailable)",
			Detail:    commandLine(exe, args),
		}, nil
	}

	// A successful task entry supersedes any Run-key entry left by an older
	// fallback install; keep only one launch path.
	_ = deleteRunValue()

	return Status{
		Installed: true,
		Backend:   "Task Scheduler (logon trigger, 2 minute delay)",
		Detail:    commandLine(exe, args),
	}, nil
}

func uninstall() (Status, error) {
	var errs []string

	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	if taskExists() {
		if out, err := runner.Run(ctx, "schtasks", "/Delete", "/TN", taskName, "/F"); err != nil {
			errs = append(errs, fmt.Sprintf("delete task: %v: %s", err, strings.TrimSpace(out)))
		}
	}
	if runValueExists() {
		if err := deleteRunValue(); err != nil {
			errs = append(errs, err.Error())
		}
	}

	st, _ := status()
	if len(errs) > 0 {
		return st, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return st, nil
}

func status() (Status, error) {
	if taskExists() {
		return Status{
			Installed: true,
			Backend:   "Task Scheduler (logon trigger)",
			Detail:    "task: " + taskName,
		}, nil
	}
	if runValueExists() {
		return Status{
			Installed: true,
			Backend:   "HKCU Run key",
			Detail:    runKeyPath + `\` + runValueName,
		}, nil
	}
	return Status{Installed: false, Backend: "none"}, nil
}

func taskExists() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := runner.Run(ctx, "schtasks", "/Query", "/TN", taskName)
	return err == nil
}

func runValueExists() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := runner.Run(ctx, "reg", "query", runKeyPath, "/v", runValueName)
	return err == nil
}

func createTask(exe string, args []string, userID string) error {
	dir, err := os.MkdirTemp("", "upall-autostart-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "upall-autostart.xml")
	if err := os.WriteFile(path, taskXMLBytes(taskXML(exe, args, userID)), 0o600); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	out, err := runner.Run(ctx, "schtasks", "/Create", "/TN", taskName, "/XML", path, "/F")
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func addRunValue(exe string, args []string) error {
	value := quoteWindows(exe)
	for _, a := range args {
		value += " " + quoteWindows(a)
	}
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	out, err := runner.Run(ctx, "reg", "add", runKeyPath, "/v", runValueName, "/t", "REG_SZ", "/d", value, "/f")
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func deleteRunValue() error {
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	out, err := runner.Run(ctx, "reg", "delete", runKeyPath, "/v", runValueName, "/f")
	if err != nil {
		return fmt.Errorf("delete run value: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func taskXML(exe string, args []string, userID string) string {
	var argXML strings.Builder
	for i, a := range args {
		if i > 0 {
			argXML.WriteString(" ")
		}
		argXML.WriteString(xmlEscape(quoteWindows(a)))
	}

	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Update installed developer tools and package managers with upall at logon.</Description>
    <URI>\` + xmlEscape(taskName) + `</URI>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>` + xmlEscape(userID) + `</UserId>
      <Delay>PT2M</Delay>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + xmlEscape(userID) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT2H</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + xmlEscape(exe) + `</Command>
      <Arguments>` + argXML.String() + `</Arguments>
    </Exec>
  </Actions>
</Task>
`
}

// taskXMLBytes encodes the task definition as UTF-16LE with a BOM, which is
// what schtasks /XML expects.
func taskXMLBytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(u)*2)
	buf[0], buf[1] = 0xFF, 0xFE
	for i, r := range u {
		binary.LittleEndian.PutUint16(buf[2+i*2:], r)
	}
	return buf
}

// quoteWindows quotes an argument using the CommandLineToArgvW rules.
func quoteWindows(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\n\v\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range s {
		switch r {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteRune(r)
			backslashes = 0
		default:
			b.WriteString(strings.Repeat(`\`, backslashes))
			backslashes = 0
			b.WriteRune(r)
		}
	}
	b.WriteString(strings.Repeat(`\`, backslashes*2))
	b.WriteByte('"')
	return b.String()
}
