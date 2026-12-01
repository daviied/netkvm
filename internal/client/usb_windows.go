//go:build windows

package client

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Windows uses usbip-win2 (https://github.com/vadimgrn/usbip-win2).

func findUsbip(custom string) string {
	if custom != "" {
		return custom
	}
	if p, err := exec.LookPath("usbip.exe"); err == nil {
		return p
	}
	for _, env := range []string{"ProgramFiles", "ProgramW6432"} {
		p := filepath.Join(os.Getenv(env), "USBip", "usbip.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func usbSupported(custom string) (bool, string) {
	if findUsbip(custom) == "" {
		return false, "usbip-win2 is not installed (needed for non-keyboard/mouse USB devices)"
	}
	return true, ""
}

func runHidden(exe string, args ...string) (string, error) {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var portRe = regexp.MustCompile(`(?i)port\s*:?\s*(\d+)`)

func usbAttach(custom, host, busid string) (string, error) {
	exe := findUsbip(custom)
	out, err := runHidden(exe, "attach", "-r", host, "-b", busid)
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	if m := portRe.FindStringSubmatch(out); m != nil {
		return m[1], nil
	}
	return "?", nil
}

func usbDetach(custom, port string) {
	if port == "" || port == "?" {
		return
	}
	runHidden(findUsbip(custom), "detach", "-p", port)
}
