package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hellenicdev/upall/internal/updaters"
)

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	fn()
	w.Close()
	out := <-done
	r.Close()
	return out
}

func longOutput() string {
	var lines []string
	for i := 1; i <= 50; i++ {
		lines = append(lines, fmt.Sprintf("line-%02d", i))
	}
	return strings.Join(lines, "\n")
}

func TestPrintIndentedFullOutput(t *testing.T) {
	out := longOutput()

	truncated := captureStdout(t, func() { printIndented(out, 0, false) })
	if !strings.Contains(truncated, "lines omitted") {
		t.Fatal("expected default output to be truncated")
	}
	if strings.Contains(truncated, "line-30") {
		t.Fatal("expected middle lines to be omitted by default")
	}

	full := captureStdout(t, func() { printIndented(out, 0, true) })
	if strings.Contains(full, "lines omitted") {
		t.Fatal("expected full output to have no omitted lines")
	}
	for i := 1; i <= 50; i++ {
		line := fmt.Sprintf("line-%02d", i)
		if !strings.Contains(full, line) {
			t.Fatalf("expected %q in full output", line)
		}
	}
}

func TestRunSequentialFullOutput(t *testing.T) {
	out := longOutput()
	detected := []updaters.Updater{
		{
			Name:    "fake-ok",
			Command: "fake",
			Detect:  func() bool { return true },
			Run:     func(context.Context) (string, error) { return out, nil },
		},
		{
			Name:    "fake-fail",
			Command: "fake",
			Detect:  func() bool { return true },
			Run:     func(context.Context) (string, error) { return out, fmt.Errorf("exit status 1") },
		},
	}

	got := captureStdout(t, func() {
		runSequential(context.Background(), detected, time.Minute, false, false, true, false)
	})
	if strings.Contains(got, "lines omitted") {
		t.Fatal("expected no truncation with fullOutput")
	}
	if count := strings.Count(got, "line-30"); count != 2 {
		t.Fatalf("expected full output for both updaters, got %d occurrences of middle line", count)
	}
}
