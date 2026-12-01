//go:build linux

package host

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	sysUSB      = "/sys/bus/usb/devices"
	sysStubDrv  = "/sys/bus/usb/drivers/usbip-host"
	sysInput    = "/sys/class/input"
	usbipAvail  = 1
	usbipUsed   = 2
	usbipErrSts = 3
)

var busidRe = regexp.MustCompile(`^\d+-[\d.]+$`)

type inputNode struct {
	Event   string // e.g. event5
	Name    string
	IsKbd   bool
	IsMouse bool
	HiRes   bool
	HasKey  bool
	HasRel  bool
}

type usbDev struct {
	BusID        string
	SysPath      string
	VID, PID     string
	Serial       string
	Manufacturer string
	Product      string
	Class        string
	Driver       string
	HIDBoot      bool // has HID boot keyboard/mouse interface
	Nodes        []inputNode
}

func (u *usbDev) StableKey() string {
	if u.Serial != "" {
		return u.VID + ":" + u.PID + ":" + u.Serial
	}
	return u.VID + ":" + u.PID + "@" + u.BusID
}

func (u *usbDev) DisplayName() string {
	n := strings.TrimSpace(u.Manufacturer + " " + u.Product)
	if n == "" {
		n = "USB device " + u.VID + ":" + u.PID
	}
	return n
}

func readAttr(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeAttr(p, v string) error {
	return os.WriteFile(p, []byte(v), 0o200)
}

// parseBitmap parses a sysfs capability bitmap ("1 0 fffe") into a bit test.
func parseBitmap(s string) func(int) bool {
	f := strings.Fields(s)
	words := make([]uint64, len(f))
	for i := range f {
		v, _ := strconv.ParseUint(f[len(f)-1-i], 16, 64)
		words[i] = v
	}
	return func(n int) bool {
		w := n / 64
		if w >= len(words) {
			return false
		}
		return words[w]&(1<<(uint(n)%64)) != 0
	}
}

func scanUSB() map[string]*usbDev {
	out := map[string]*usbDev{}
	ents, _ := os.ReadDir(sysUSB)
	for _, e := range ents {
		id := e.Name()
		if !busidRe.MatchString(id) {
			continue
		}
		p := filepath.Join(sysUSB, id)
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		d := &usbDev{
			BusID:        id,
			SysPath:      real,
			VID:          readAttr(p + "/idVendor"),
			PID:          readAttr(p + "/idProduct"),
			Serial:       readAttr(p + "/serial"),
			Manufacturer: readAttr(p + "/manufacturer"),
			Product:      readAttr(p + "/product"),
			Class:        readAttr(p + "/bDeviceClass"),
		}
		if l, err := os.Readlink(p + "/driver"); err == nil {
			d.Driver = filepath.Base(l)
		}
		ifs, _ := filepath.Glob(p + "/" + id + ":*")
		for _, ip := range ifs {
			if readAttr(ip+"/bInterfaceClass") == "03" && readAttr(ip+"/bInterfaceSubClass") == "01" {
				pr := readAttr(ip + "/bInterfaceProtocol")
				if pr == "01" || pr == "02" {
					d.HIDBoot = true
				}
			}
		}
		out[id] = d
	}
	// Attach evdev nodes to their USB device.
	evs, _ := filepath.Glob(sysInput + "/event*")
	for _, ev := range evs {
		real, err := filepath.EvalSymlinks(ev)
		if err != nil {
			continue
		}
		var dev *usbDev
		for dir := real; dir != "/" && dir != "."; dir = filepath.Dir(dir) {
			if busidRe.MatchString(filepath.Base(dir)) {
				dev = out[filepath.Base(dir)]
				break
			}
		}
		if dev == nil {
			continue
		}
		caps := ev + "/device/capabilities/"
		evb := parseBitmap(readAttr(caps + "ev"))
		keyb := parseBitmap(readAttr(caps + "key"))
		relb := parseBitmap(readAttr(caps + "rel"))
		n := inputNode{
			Event:  filepath.Base(ev),
			Name:   readAttr(ev + "/device/name"),
			HasKey: evb(1),
			HasRel: evb(2),
		}
		n.IsKbd = n.HasKey && keyb(30) && keyb(44) && keyb(57) // A, Z, Space
		n.IsMouse = n.HasRel && relb(0) && relb(1) && keyb(0x110)
		n.HiRes = relb(0x0b)
		dev.Nodes = append(dev.Nodes, n)
	}
	return out
}

func (u *usbDev) hasInput() bool {
	for _, n := range u.Nodes {
		if n.IsKbd || n.IsMouse {
			return true
		}
	}
	return false
}

// ---- USB/IP host (stub driver) helpers ----

func loadStubModule() {
	if _, err := os.Stat(sysStubDrv); err == nil {
		return
	}
	if out, err := exec.Command("modprobe", "usbip-host").CombinedOutput(); err != nil {
		logf("modprobe usbip-host failed: %v %s", err, out)
	}
}

func usbipBind(busid string) error {
	loadStubModule()
	p := filepath.Join(sysUSB, busid)
	if l, err := os.Readlink(p + "/driver"); err == nil {
		if filepath.Base(l) == "usbip-host" {
			return nil
		}
		if err := writeAttr(p+"/driver/unbind", busid); err != nil {
			return fmt.Errorf("unbind %s: %w", busid, err)
		}
	}
	if err := writeAttr(sysStubDrv+"/match_busid", "add "+busid); err != nil {
		return fmt.Errorf("match_busid add %s: %w", busid, err)
	}
	if err := writeAttr(sysStubDrv+"/bind", busid); err != nil {
		return fmt.Errorf("bind %s: %w", busid, err)
	}
	return nil
}

func usbipUnbind(busid string) {
	p := filepath.Join(sysUSB, busid)
	if l, err := os.Readlink(p + "/driver"); err == nil && filepath.Base(l) == "usbip-host" {
		usbipKick(busid)
		writeAttr(sysStubDrv+"/unbind", busid)
	}
	writeAttr(sysStubDrv+"/match_busid", "del "+busid)
	writeAttr("/sys/bus/usb/drivers_probe", busid)
}

func usbipStatus(busid string) int {
	v, err := strconv.Atoi(readAttr(filepath.Join(sysUSB, busid, "usbip_status")))
	if err != nil {
		return 0
	}
	return v
}

// usbipKick drops the current remote attachment of a device.
func usbipKick(busid string) {
	if usbipStatus(busid) != usbipUsed {
		return
	}
	if err := writeAttr(filepath.Join(sysUSB, busid, "usbip_sockfd"), "-1"); err != nil {
		logf("kick %s: %v", busid, err)
	}
	for i := 0; i < 40 && usbipStatus(busid) == usbipUsed; i++ {
		time.Sleep(25 * time.Millisecond)
	}
}
