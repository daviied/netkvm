//go:build linux

package host

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// portOffTime is how long the port stays off during a power cycle.
const portOffTime = 2 * time.Second

// portPath returns the sysfs directory of the hub port a device uses.
func portPath(busid string) (string, error) {
	bus, rest, ok := strings.Cut(busid, "-")
	if !ok || bus == "" || rest == "" {
		return "", fmt.Errorf("bad bus id %q", busid)
	}
	if i := strings.LastIndex(busid, "."); i >= 0 {
		parent, port := busid[:i], busid[i+1:]
		return filepath.Join(sysUSB, parent, parent+":1.0", parent+"-port"+port), nil
	}
	// on a root hub port
	return filepath.Join(sysUSB, "usb"+bus, bus+"-0:1.0", "usb"+bus+"-port"+rest), nil
}

// usbReset sends a USB port reset to a device (USBDEVFS_RESET).
func usbReset(busid string) error {
	p := filepath.Join(sysUSB, busid)
	bn, err1 := strconv.Atoi(readAttr(p + "/busnum"))
	dn, err2 := strconv.Atoi(readAttr(p + "/devnum"))
	if err1 != nil || err2 != nil {
		return errors.New("device not found")
	}
	f, err := os.OpenFile(fmt.Sprintf("/dev/bus/usb/%03d/%03d", bn, dn), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	const usbdevfsReset = 0x5514 // _IO('U', 20)
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, f.Fd(), usbdevfsReset, 0); e != 0 {
		return e
	}
	return nil
}

// PowerCycle turns a device's hub port off and on again, so the device
// disconnects and reconnects as if it were unplugged. Hubs with per-port
// power switching also cut its power; ganged hubs keep power on. If the port
// cannot be switched, it falls back to a USB reset.
func (h *Hub) PowerCycle(busid string) error {
	h.mu.Lock()
	d := h.devices[busid]
	if d == nil {
		h.mu.Unlock()
		return errors.New("no such device")
	}
	if h.cycling[busid] {
		h.mu.Unlock()
		return errors.New("already power cycling")
	}
	h.cycling[busid] = true
	name, attached := d.Name, d.attachedTo != ""
	h.releaseSent(d)
	h.markDirty()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.cycling, busid)
		h.markDirty()
		h.mu.Unlock()
	}()

	if attached {
		usbipKick(busid) // let the client detach cleanly first
	}
	method := "port off/on"
	err := func() error {
		p, err := portPath(busid)
		if err != nil {
			return err
		}
		if _, err := os.Stat(p + "/disable"); err != nil {
			return errors.New("port switching not supported (kernel or hub)")
		}
		if err := writeAttr(p+"/disable", "1"); err != nil {
			return err
		}
		time.Sleep(portOffTime)
		return writeAttr(p+"/disable", "0")
	}()
	if err != nil {
		logf("power cycle %s (%s): %v; trying USB reset", busid, name, err)
		method = "USB reset"
		err = usbReset(busid)
	}
	if err != nil {
		logf("power cycle %s (%s) failed: %v", busid, name, err)
		return err
	}
	logf("power cycle %s (%s): done (%s)", busid, name, method)
	time.Sleep(time.Second) // let it enumerate before clearing the flag
	return nil
}
