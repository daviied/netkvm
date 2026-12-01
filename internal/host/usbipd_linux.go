//go:build linux

package host

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Minimal USB/IP server (replaces usbipd). Only the client that owns a
// device (matched by source IP) may list or import it.

const (
	usbipVersion  = 0x0111
	opReqDevlist  = 0x8005
	opRepDevlist  = 0x0005
	opReqImport   = 0x8003
	opRepImport   = 0x0003
	usbipStOK     = 0
	usbipStNA     = 1
	usbDevStructN = 312
)

func (h *Hub) ServeUSBIP(addr string) error {
	ln, err := h.listenTCP(addr)
	if err != nil {
		return err
	}
	logf("USB/IP server on %s", addr)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go h.handleUSBIP(c.(*net.TCPConn))
	}
}

// prepareImport binds a device to usbip-host for an import.
func (h *Hub) prepareImport(busid string) bool {
	h.mu.Lock()
	d := h.devices[busid]
	if d == nil || d.importing {
		h.mu.Unlock()
		return false
	}
	d.importing = true
	h.mu.Unlock()
	for i := 0; i < 80; i++ { // wait for a running unbind to finish
		h.mu.Lock()
		busy := d.unbinding
		h.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := usbipBind(busid); err != nil {
		logf("%v", err)
		h.mu.Lock()
		d.bindErr = err.Error()
		h.mu.Unlock()
		return false
	}
	for i := 0; i < 80 && usbipStatus(busid) != usbipAvail; i++ {
		time.Sleep(25 * time.Millisecond)
	}
	h.mu.Lock()
	d.bound, d.bindErr = true, ""
	h.mu.Unlock()
	return true
}

func (h *Hub) endImport(busid string) {
	h.mu.Lock()
	if d := h.devices[busid]; d != nil {
		d.importing = false
	}
	h.mu.Unlock()
}

func usbSpeed(busid string) uint32 {
	switch readAttr(filepath.Join(sysUSB, busid, "speed")) {
	case "1.5":
		return 1
	case "12":
		return 2
	case "480":
		return 3
	case "5000":
		return 5
	case "10000", "20000":
		return 6
	}
	return 0
}

func hexAttr(p string, bits int) uint64 {
	v, _ := strconv.ParseUint(readAttr(p), 16, bits)
	return v
}

func decAttr(p string) uint64 {
	v, _ := strconv.ParseUint(strings.TrimSpace(readAttr(p)), 10, 32)
	return v
}

// encodeDevice builds struct usbip_usb_device (312 bytes) and optionally the
// interface list.
func encodeDevice(busid string, withIfaces bool) []byte {
	p := filepath.Join(sysUSB, busid)
	real, _ := filepath.EvalSymlinks(p)
	b := make([]byte, usbDevStructN)
	copy(b[0:256], real)
	copy(b[256:288], busid)
	be := binary.BigEndian
	be.PutUint32(b[288:], uint32(decAttr(p+"/busnum")))
	be.PutUint32(b[292:], uint32(decAttr(p+"/devnum")))
	be.PutUint32(b[296:], usbSpeed(busid))
	be.PutUint16(b[300:], uint16(hexAttr(p+"/idVendor", 16)))
	be.PutUint16(b[302:], uint16(hexAttr(p+"/idProduct", 16)))
	be.PutUint16(b[304:], uint16(hexAttr(p+"/bcdDevice", 16)))
	b[306] = byte(hexAttr(p+"/bDeviceClass", 8))
	b[307] = byte(hexAttr(p+"/bDeviceSubClass", 8))
	b[308] = byte(hexAttr(p+"/bDeviceProtocol", 8))
	b[309] = byte(decAttr(p + "/bConfigurationValue"))
	b[310] = byte(decAttr(p + "/bNumConfigurations"))
	nIf := byte(decAttr(p + "/bNumInterfaces"))
	b[311] = nIf
	if withIfaces {
		cfg := readAttr(p + "/bConfigurationValue")
		for i := 0; i < int(nIf); i++ {
			ip := fmt.Sprintf("%s/%s:%s.%d", p, busid, cfg, i)
			b = append(b,
				byte(hexAttr(ip+"/bInterfaceClass", 8)),
				byte(hexAttr(ip+"/bInterfaceSubClass", 8)),
				byte(hexAttr(ip+"/bInterfaceProtocol", 8)),
				0)
		}
	}
	return b
}

func opHeader(code uint16, status uint32) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint16(b, usbipVersion)
	binary.BigEndian.PutUint16(b[2:], code)
	binary.BigEndian.PutUint32(b[4:], status)
	return b
}

func (h *Hub) handleUSBIP(c *net.TCPConn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	ip := c.RemoteAddr().(*net.TCPAddr).IP.String()
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return
	}
	code := binary.BigEndian.Uint16(hdr[2:])
	switch code {
	case opReqDevlist:
		ids := h.usbOwnedByIP(ip, false)
		out := opHeader(opRepDevlist, usbipStOK)
		out = binary.BigEndian.AppendUint32(out, uint32(len(ids)))
		for _, id := range ids {
			out = append(out, encodeDevice(id, true)...)
		}
		c.Write(out)
	case opReqImport:
		bid := make([]byte, 32)
		if _, err := io.ReadFull(c, bid); err != nil {
			return
		}
		busid := strings.TrimRight(string(bid), "\x00")
		ok := false
		for _, id := range h.usbOwnedByIP(ip, true) {
			if id == busid {
				ok = true
			}
		}
		if ok {
			ok = h.prepareImport(busid)
			defer h.endImport(busid)
		}
		if !ok || usbipStatus(busid) != usbipAvail {
			logf("USB/IP import of %s from %s refused", busid, ip)
			c.Write(opHeader(opRepImport, usbipStNA))
			return
		}
		f, err := c.File()
		if err != nil {
			c.Write(opHeader(opRepImport, usbipStNA))
			return
		}
		defer f.Close()
		fd := int(f.Fd())
		unix.SetNonblock(fd, false)
		if err := writeAttr(filepath.Join(sysUSB, busid, "usbip_sockfd"), strconv.Itoa(fd)); err != nil {
			logf("export %s: %v", busid, err)
			unix.Write(fd, opHeader(opRepImport, usbipStNA))
			return
		}
		reply := append(opHeader(opRepImport, usbipStOK), encodeDevice(busid, false)...)
		unix.Write(fd, reply)
		logf("USB/IP: %s attached by %s", busid, ip)
		h.markAttached(busid, ip)
	default:
		logf("USB/IP: unknown op %#x from %s", code, ip)
	}
}
