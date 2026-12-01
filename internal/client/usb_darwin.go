//go:build darwin

package client

import "errors"

func usbSupported(string) (bool, string) {
	return false, "macOS has no USB/IP driver; only keyboard and mouse are forwarded"
}

func usbAttach(_, _, _ string) (string, error) { return "", errors.New("not supported on macOS") }

func usbDetach(_, _ string) {}
