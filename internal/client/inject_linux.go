//go:build linux

package client

import (
	"encoding/binary"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetRelBit  = 0x40045566
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	uiDevSetup   = 0x405c5503

	evSyn = 0
	evKey = 1
	evRel = 2
)

type uinputSetup struct {
	bustype, vendor, product, version uint16
	name                              [80]byte
	ffEffectsMax                      uint32
}

type uinputDev struct{ f *os.File }

func ioctl(fd uintptr, req, arg uintptr) error {
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

func newUinput(name string, product uint16, keyBits []int, relBits []int) (*uinputDev, error) {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w (is the netkvm udev rule installed and are you logged in locally?)", err)
	}
	fd := f.Fd()
	ioctl(fd, uiSetEvBit, evKey)
	ioctl(fd, uiSetEvBit, evSyn)
	if len(relBits) > 0 {
		ioctl(fd, uiSetEvBit, evRel)
	}
	for _, k := range keyBits {
		ioctl(fd, uiSetKeyBit, uintptr(k))
	}
	for _, r := range relBits {
		ioctl(fd, uiSetRelBit, uintptr(r))
	}
	s := uinputSetup{bustype: 0x03, vendor: 0x1d6b, product: product, version: 1}
	copy(s.name[:], name)
	if err := ioctl(fd, uiDevSetup, uintptr(unsafe.Pointer(&s))); err != nil {
		f.Close()
		return nil, fmt.Errorf("UI_DEV_SETUP: %w", err)
	}
	if err := ioctl(fd, uiDevCreate, 0); err != nil {
		f.Close()
		return nil, fmt.Errorf("UI_DEV_CREATE: %w", err)
	}
	return &uinputDev{f: f}, nil
}

func (u *uinputDev) emit(evs ...[3]int32) {
	buf := make([]byte, 24*(len(evs)+1))
	for i, e := range append(evs, [3]int32{evSyn, 0, 0}) {
		o := i * 24
		binary.LittleEndian.PutUint16(buf[o+16:], uint16(e[0]))
		binary.LittleEndian.PutUint16(buf[o+18:], uint16(e[1]))
		binary.LittleEndian.PutUint32(buf[o+20:], uint32(e[2]))
	}
	u.f.Write(buf)
}

func (u *uinputDev) close() {
	ioctl(u.f.Fd(), uiDevDestroy, 0)
	u.f.Close()
}

type linuxInjector struct{ kbd, mouse *uinputDev }

func newRawInjector() (rawInjector, error) {
	var kb []int
	for k := 1; k < 256; k++ {
		kb = append(kb, k)
	}
	kbd, err := newUinput("NetKVM Keyboard", 1, kb, nil)
	if err != nil {
		return nil, err
	}
	var mb []int
	for b := 0x110; b <= 0x117; b++ {
		mb = append(mb, b)
	}
	mouse, err := newUinput("NetKVM Mouse", 2, mb, []int{0, 1, 6, 8, 11, 12})
	if err != nil {
		kbd.close()
		return nil, err
	}
	return &linuxInjector{kbd: kbd, mouse: mouse}, nil
}

func (l *linuxInjector) Key(code uint16, value int) {
	l.kbd.emit([3]int32{evKey, int32(code), int32(value)})
}

func (l *linuxInjector) Move(dx, dy int32) {
	var evs [][3]int32
	if dx != 0 {
		evs = append(evs, [3]int32{evRel, 0, dx})
	}
	if dy != 0 {
		evs = append(evs, [3]int32{evRel, 1, dy})
	}
	l.mouse.emit(evs...)
}

func (l *linuxInjector) Button(code uint16, down bool) {
	v := int32(0)
	if down {
		v = 1
	}
	l.mouse.emit([3]int32{evKey, int32(code), v})
}

// accumulated low-res remainders
var wheelRemV, wheelRemH int32

func (l *linuxInjector) Wheel(v, h int32) {
	var evs [][3]int32
	if v != 0 {
		evs = append(evs, [3]int32{evRel, 11, v})
		wheelRemV += v
		if n := wheelRemV / 120; n != 0 {
			evs = append(evs, [3]int32{evRel, 8, n})
			wheelRemV -= n * 120
		}
	}
	if h != 0 {
		evs = append(evs, [3]int32{evRel, 12, h})
		wheelRemH += h
		if n := wheelRemH / 120; n != 0 {
			evs = append(evs, [3]int32{evRel, 6, n})
			wheelRemH -= n * 120
		}
	}
	l.mouse.emit(evs...)
}

func (l *linuxInjector) Close() { l.kbd.close(); l.mouse.close() }
