//go:build windows

package client

import "strings"

// isWireless uses the adapter's friendly name ("Wi-Fi", "Wireless ...", "WLAN").
func isWireless(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"wi-fi", "wifi", "wireless", "wlan"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}
