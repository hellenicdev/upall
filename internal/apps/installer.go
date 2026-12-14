package apps

import (
	"errors"
	"os/exec"
)

// classifyInstaller interprets the exit code of a silent installer. Windows
// Installer uses 3010 (reboot required) and 1641 (reboot initiated); both are
// successful installs.
func classifyInstaller(err error, out string) (string, bool, error) {
	if err == nil {
		return out, false, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case 0:
			return out, false, nil
		case 3010, 1641:
			return out, true, nil
		}
	}
	return out, false, err
}
