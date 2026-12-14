//go:build !experimental

package main

import (
	"fmt"
	"os"
)

const experimentalBuild = false

// runExecutables exists in stable builds only to reserve the command name and
// explain how to get a pre-release build. No discovery, download, or installer
// code is compiled into stable binaries.
func runExecutables(args []string) int {
	fmt.Fprintln(os.Stderr, "upall executables is experimental and is not included in stable builds.")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Install a pre-release build to try it, for example v0.2.0-alpha.1:")
	fmt.Fprintln(os.Stderr, "  https://github.com/hellenicdev/upall/releases")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "It is not stable and can break applications. Read the README before using it.")
	return 2
}
