//go:build linux

package client

import (
	"os"
	"strings"
)

func isWireless(name string) bool {
	if _, err := os.Stat("/sys/class/net/" + name + "/wireless"); err == nil {
		return true
	}
	return strings.HasPrefix(name, "wl")
}
