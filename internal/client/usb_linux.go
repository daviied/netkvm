//go:build linux

package client

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

const vhciDir = "/sys/devices/platform/vhci_hcd.0"

func usbSupported(string) (bool, string) {
	if _, err := os.Stat(vhciDir); err != nil {
		exec.Command("modprobe", "vhci-hcd").Run()
		if _, err := os.Stat(vhciDir); err != nil {
			return false, "vhci-hcd kernel module not loaded (sudo modprobe vhci-hcd)"
		}
	}
	return true, ""
}

func usbAttach(_, host, busid string) (string, error) {
	if os.Geteuid() == 0 {
		return VHCIAttach(host, busid)
	}
	self, _ := os.Executable()
	out, err := exec.Command("sudo", "-n", self, "usbip-attach", host, busid).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func usbDetach(_, port string) {
	if port == "" {
		return
	}
	if os.Geteuid() == 0 {
		VHCIDetach(port)
		return
	}
	self, _ := os.Executable()
	exec.Command("sudo", "-n", self, "usbip-detach", port).Run()
}

// VHCIAttach imports busid from host over USB/IP and plugs it into vhci_hcd.
// Requires root. Returns the vhci port number.
func VHCIAttach(host, busid string) (string, error) {
	if len(busid) > 31 {
		return "", errors.New("bad busid")
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(proto.USBIPPort)), 5*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	req := make([]byte, 40)
	binary.BigEndian.PutUint16(req, 0x0111)
	binary.BigEndian.PutUint16(req[2:], 0x8003)
	copy(req[8:], busid)
	if _, err := conn.Write(req); err != nil {
		return "", err
	}
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return "", err
	}
	if st := binary.BigEndian.Uint32(hdr[4:]); st != 0 {
		return "", fmt.Errorf("host refused import (status %d)", st)
	}
	dev := make([]byte, 312)
	if _, err := io.ReadFull(conn, dev); err != nil {
		return "", err
	}
	busnum := binary.BigEndian.Uint32(dev[288:])
	devnum := binary.BigEndian.Uint32(dev[292:])
	speed := binary.BigEndian.Uint32(dev[296:])
	port, err := freeVHCIPort(speed >= 5)
	if err != nil {
		return "", err
	}
	f, err := conn.(*net.TCPConn).File()
	if err != nil {
		return "", err
	}
	defer f.Close()
	conn.SetDeadline(time.Time{})
	line := fmt.Sprintf("%d %d %d %d", port, f.Fd(), busnum<<16|devnum, speed)
	if err := os.WriteFile(vhciDir+"/attach", []byte(line), 0o200); err != nil {
		return "", fmt.Errorf("vhci attach: %w", err)
	}
	return strconv.Itoa(port), nil
}

func VHCIDetach(port string) error {
	if _, err := strconv.Atoi(port); err != nil {
		return errors.New("bad port")
	}
	return os.WriteFile(vhciDir+"/detach", []byte(port), 0o200)
}

// freeVHCIPort finds an unused vhci port of the right hub type (hs/ss).
func freeVHCIPort(super bool) (int, error) {
	files, _ := filepath.Glob(vhciDir + "/status*")
	want := "hs"
	if super {
		want = "ss"
	}
	for _, fp := range files {
		f, err := os.Open(fp)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fl := strings.Fields(sc.Text())
			// hub port sta spd dev sockfd local_busid
			if len(fl) < 3 || fl[0] != want {
				continue
			}
			if fl[2] == "004" { // VDEV_ST_NULL
				p, err := strconv.Atoi(fl[1])
				if err == nil {
					f.Close()
					return p, nil
				}
			}
		}
		f.Close()
	}
	return 0, errors.New("no free vhci port")
}
