//go:build darwin

package client

import (
	"os/exec"
	"strings"
)

// isWireless asks networksetup which device is the Wi-Fi port.
func isWireless(name string) bool {
	out, err := exec.Command("networksetup", "-listallhardwareports").Output()
	if err != nil {
		return false
	}
	lines := strings.Split(string(out), "\n")
	for i, l := range lines {
		if strings.Contains(l, "Wi-Fi") || strings.Contains(l, "AirPort") {
			if i+1 < len(lines) && strings.TrimSpace(strings.TrimPrefix(lines[i+1], "Device:")) == name {
				return true
			}
		}
	}
	return false
}
