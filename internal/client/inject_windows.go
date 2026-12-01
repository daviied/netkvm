//go:build windows

package client

import (
	"unsafe"

	"github.com/daviied/netkvm/internal/keys"
	"golang.org/x/sys/windows"
)

var (
	user32        = windows.NewLazySystemDLL("user32.dll")
	procSendInput = user32.NewProc("SendInput")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	keyeventfExtended = 0x0001
	keyeventfKeyUp    = 0x0002
	keyeventfScancode = 0x0008

	mouseMove      = 0x0001
	mouseLeftDown  = 0x0002
	mouseLeftUp    = 0x0004
	mouseRightDown = 0x0008
	mouseRightUp   = 0x0010
	mouseMidDown   = 0x0020
	mouseMidUp     = 0x0040
	mouseXDown     = 0x0080
	mouseXUp       = 0x0100
	mouseWheel     = 0x0800
	mouseHWheel    = 0x1000
)

type mouseInput struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	extra     uintptr
}

type keybdInput struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	extra    uintptr
}

// INPUT is 40 bytes on 64-bit Windows: type + padding + 32-byte union.
type winInput struct {
	typ uint32
	mi  mouseInput
}

type winKeyInput struct {
	typ uint32
	ki  keybdInput
	_   [8]byte
}

func init() {
	if unsafe.Sizeof(winInput{}) != unsafe.Sizeof(winKeyInput{}) {
		panic("INPUT size mismatch")
	}
}

type winInjector struct{}

func newRawInjector() (rawInjector, error) { return &winInjector{}, nil }

func sendMouse(mi mouseInput) {
	in := winInput{typ: inputMouse, mi: mi}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (w *winInjector) Key(code uint16, value int) {
	k, ok := keys.Windows(code)
	if !ok {
		return
	}
	in := winKeyInput{typ: inputKeyboard}
	if k.VK != 0 {
		in.ki.vk = k.VK
	} else {
		in.ki.scan = k.Scan
		in.ki.flags = keyeventfScancode
	}
	if k.Extended {
		in.ki.flags |= keyeventfExtended
	}
	if value == 0 {
		in.ki.flags |= keyeventfKeyUp
	}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func (w *winInjector) Move(dx, dy int32) {
	sendMouse(mouseInput{dx: dx, dy: dy, flags: mouseMove})
}

func (w *winInjector) Button(code uint16, down bool) {
	var f, data uint32
	switch code {
	case keys.BtnLeft:
		f = pick(down, mouseLeftDown, mouseLeftUp)
	case keys.BtnRight:
		f = pick(down, mouseRightDown, mouseRightUp)
	case keys.BtnMiddle:
		f = pick(down, mouseMidDown, mouseMidUp)
	case keys.BtnSide, keys.BtnBack:
		f, data = pick(down, mouseXDown, mouseXUp), 1 // XBUTTON1 = back
	case keys.BtnExtra, keys.BtnForward:
		f, data = pick(down, mouseXDown, mouseXUp), 2 // XBUTTON2 = forward
	default:
		return
	}
	sendMouse(mouseInput{flags: f, mouseData: data})
}

func pick(c bool, a, b uint32) uint32 {
	if c {
		return a
	}
	return b
}

func (w *winInjector) Wheel(v, h int32) {
	if v != 0 {
		sendMouse(mouseInput{flags: mouseWheel, mouseData: uint32(v)})
	}
	if h != 0 {
		sendMouse(mouseInput{flags: mouseHWheel, mouseData: uint32(h)})
	}
}

func (w *winInjector) Close() {}
