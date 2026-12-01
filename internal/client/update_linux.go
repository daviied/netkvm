//go:build linux

package client

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// installUpdate installs the .deb through pkexec (password prompt), then
// restarts this program with the new binary.
func installUpdate(path string) error {
	out, err := exec.Command("pkexec", "/usr/bin/apt-get", "install", "-y", "--allow-downgrades", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(self, os.Args, os.Environ())
}
