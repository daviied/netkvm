//go:build windows

package client

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// installUpdate runs the Inno Setup installer silently. The installer closes
// this program and starts the new version through the scheduled task.
func installUpdate(path string) error {
	cmd := exec.Command(path, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		time.Sleep(time.Second)
		os.Exit(0)
	}()
	return nil
}
