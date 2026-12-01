//go:build darwin

package client

import (
	"fmt"
	"os/exec"
	"strings"
)

// installUpdate asks for an administrator password, then runs the package
// installer. The package restarts NetKVM through its LaunchAgent.
func installUpdate(path string) error {
	if strings.ContainsAny(path, "\"'\\") {
		return fmt.Errorf("unsafe path")
	}
	script := fmt.Sprintf(`do shell script "/usr/sbin/installer -pkg '%s' -target /" with administrator privileges`, path)
	out, err := exec.Command("osascript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
