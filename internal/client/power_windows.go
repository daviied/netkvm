//go:build windows

package client

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pRegisterClassExW     = user32.NewProc("RegisterClassExW")
	pCreateWindowExW      = user32.NewProc("CreateWindowExW")
	pDefWindowProcW       = user32.NewProc("DefWindowProcW")
	pGetMessageW          = user32.NewProc("GetMessageW")
	pTranslateMessage     = user32.NewProc("TranslateMessage")
	pDispatchMessageW     = user32.NewProc("DispatchMessageW")
	pRegisterPowerSetting = user32.NewProc("RegisterPowerSettingNotification")
)

const (
	wmPowerBroadcast      = 0x0218
	pbtAPMSuspend         = 0x0004
	pbtAPMResumeSuspend   = 0x0007
	pbtAPMResumeAutomatic = 0x0012
	pbtPowerSettingChange = 0x8013
)

// GUID_CONSOLE_DISPLAY_STATE: data 0 = off, 1 = on, 2 = dimmed.
var guidConsoleDisplay = windows.GUID{Data1: 0x6FE69556, Data2: 0x704A, Data3: 0x47A0,
	Data4: [8]byte{0x8F, 0x24, 0xC2, 0x8D, 0x93, 0x6F, 0xDA, 0x47}}

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type winMsg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

type powerBroadcastSetting struct {
	guid    windows.GUID
	dataLen uint32
	data    [4]byte
}

// watchPower runs a hidden top-level window (message-only windows do not get
// sleep broadcasts) and never returns while it works.
func watchPower(p *powerTracker) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cls, _ := windows.UTF16PtrFromString("NetKVMPowerWatch")
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	proc := windows.NewCallback(func(hwnd windows.HWND, msg uint32, wp, lp uintptr) uintptr {
		if msg == wmPowerBroadcast {
			switch wp {
			case pbtAPMSuspend:
				p.Sleep(true)
			case pbtAPMResumeSuspend, pbtAPMResumeAutomatic:
				p.Sleep(false)
			case pbtPowerSettingChange:
				s := (*powerBroadcastSetting)(unsafe.Add(nil, lp)) // lParam points to the setting
				if s.guid == guidConsoleDisplay {
					p.ScreenOff(s.data[0] == 0)
				}
			}
			return 1
		}
		r, _, _ := pDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wp, lp)
		return r
	})
	wc := wndClassEx{wndProc: proc, instance: inst, className: cls}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	hwnd, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)),
		0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return err
	}
	if r, _, err := pRegisterPowerSetting.Call(hwnd, uintptr(unsafe.Pointer(&guidConsoleDisplay)), 0); r == 0 {
		logf("display state notifications: %v", err)
	}
	var m winMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return errors.New("power window closed")
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
