//go:build !windows && !darwin && !linux

package autostart

import "fmt"

func install(string, []string) (Status, error) {
	return Status{}, fmt.Errorf("autostart is not supported on this platform; add a launcher that runs `upall`")
}

func uninstall() (Status, error) {
	return Status{Installed: false, Backend: "none"}, fmt.Errorf("autostart is not supported on this platform")
}

func status() (Status, error) {
	return Status{Installed: false, Backend: "unsupported"}, nil
}
