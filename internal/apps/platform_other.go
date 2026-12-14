//go:build !windows

package apps

import (
	"context"
	"errors"
)

var errUnsupportedPlatform = errors.New("upall executables currently supports Windows only")

// Supported reports whether the current platform has a discovery backend.
func Supported() bool { return false }

// UnsupportedReason explains the platform limitation.
func UnsupportedReason() string { return errUnsupportedPlatform.Error() }

// Discover is unavailable outside Windows.
func Discover() ([]InstalledApp, error) { return nil, errUnsupportedPlatform }

func isElevated() bool { return false }

func runningImageNames(context.Context) (map[string]bool, error) {
	return nil, errUnsupportedPlatform
}

func verifyAuthenticode(context.Context, string) (Signature, error) {
	return Signature{}, errUnsupportedPlatform
}

func runInstaller(context.Context, Plan, string) (string, bool, error) {
	return "", false, errUnsupportedPlatform
}
