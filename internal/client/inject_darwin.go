//go:build darwin

package client

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework ApplicationServices -framework AppKit -framework CoreGraphics
#include <ApplicationServices/ApplicationServices.h>
#import <AppKit/AppKit.h>

static CGEventSourceRef nkSrc;

static void nkInit(void) {
	nkSrc = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
}

static int nkTrusted(int prompt) {
	NSDictionary *opts = @{(__bridge id)kAXTrustedCheckOptionPrompt: prompt ? @YES : @NO};
	return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts) ? 1 : 0;
}

static void nkKey(int vk, int down, unsigned long long flags) {
	CGEventRef e = CGEventCreateKeyboardEvent(nkSrc, (CGKeyCode)vk, down ? true : false);
	CGEventSetFlags(e, (CGEventFlags)flags);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

static void nkMedia(int key, int down) {
	@autoreleasepool {
		NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeSystemDefined
			location:NSZeroPoint
			modifierFlags:(down ? 0xa00 : 0xb00)
			timestamp:0 windowNumber:0 context:nil subtype:8
			data1:((key << 16) | ((down ? 0xa : 0xb) << 8))
			data2:-1];
		CGEventPost(kCGHIDEventTap, [ev CGEvent]);
	}
}

static CGPoint nkCursor(void) {
	CGEventRef c = CGEventCreate(NULL);
	CGPoint p = CGEventGetLocation(c);
	CFRelease(c);
	return p;
}

static int nkOnDisplay(CGPoint p) {
	uint32_t n = 0;
	CGDirectDisplayID d;
	CGGetDisplaysWithPoint(p, 1, &d, &n);
	return n > 0;
}

static CGPoint nkClamp(CGPoint from, CGPoint to) {
	if (nkOnDisplay(to)) return to;
	CGPoint t = CGPointMake(to.x, from.y);
	if (nkOnDisplay(t)) return t;
	t = CGPointMake(from.x, to.y);
	if (nkOnDisplay(t)) return t;
	uint32_t n = 0;
	CGDirectDisplayID d;
	CGGetDisplaysWithPoint(from, 1, &d, &n);
	if (n == 0) d = CGMainDisplayID();
	CGRect b = CGDisplayBounds(d);
	if (to.x < b.origin.x) to.x = b.origin.x;
	if (to.y < b.origin.y) to.y = b.origin.y;
	if (to.x > b.origin.x + b.size.width - 1) to.x = b.origin.x + b.size.width - 1;
	if (to.y > b.origin.y + b.size.height - 1) to.y = b.origin.y + b.size.height - 1;
	return to;
}

// buttons: bit0 left, bit1 right, bit2 other
static void nkMove(int dx, int dy, int buttons, unsigned long long flags) {
	CGPoint p = nkCursor();
	CGPoint np = nkClamp(p, CGPointMake(p.x + dx, p.y + dy));
	CGEventType t = kCGEventMouseMoved;
	CGMouseButton b = kCGMouseButtonLeft;
	if (buttons & 1) { t = kCGEventLeftMouseDragged; }
	else if (buttons & 2) { t = kCGEventRightMouseDragged; b = kCGMouseButtonRight; }
	else if (buttons & 4) { t = kCGEventOtherMouseDragged; b = kCGMouseButtonCenter; }
	CGEventRef e = CGEventCreateMouseEvent(nkSrc, t, np, b);
	CGEventSetIntegerValueField(e, kCGMouseEventDeltaX, dx);
	CGEventSetIntegerValueField(e, kCGMouseEventDeltaY, dy);
	CGEventSetFlags(e, (CGEventFlags)flags);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

// which: 0 left, 1 right, 2+ other button number
static void nkButton(int which, int down, int clicks, unsigned long long flags) {
	CGPoint p = nkCursor();
	CGEventType t;
	if (which == 0) t = down ? kCGEventLeftMouseDown : kCGEventLeftMouseUp;
	else if (which == 1) t = down ? kCGEventRightMouseDown : kCGEventRightMouseUp;
	else t = down ? kCGEventOtherMouseDown : kCGEventOtherMouseUp;
	CGEventRef e = CGEventCreateMouseEvent(nkSrc, t, p, (CGMouseButton)which);
	CGEventSetIntegerValueField(e, kCGMouseEventClickState, clicks);
	CGEventSetIntegerValueField(e, kCGMouseEventButtonNumber, which);
	CGEventSetFlags(e, (CGEventFlags)flags);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

static void nkScroll(int v, int h) {
	CGEventRef e = CGEventCreateScrollWheelEvent(nkSrc, kCGScrollEventUnitLine, 2, v, h);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}
*/
import "C"

import (
	"time"

	"github.com/daviied/netkvm/internal/keys"
)

const (
	flagShift   = 0x00020000
	flagControl = 0x00040000
	flagOption  = 0x00080000
	flagCommand = 0x00100000
)

type macInjector struct {
	flags      uint64
	held       map[uint16]bool
	buttons    int
	lastClick  time.Time
	lastBtn    int
	clicks     int
	remV, remH int32
}

func newRawInjector() (rawInjector, error) {
	C.nkInit()
	if C.nkTrusted(1) == 0 {
		logf("macOS: grant Accessibility permission to NetKVM (System Settings > Privacy & Security > Accessibility), then restart it")
	}
	return &macInjector{held: map[uint16]bool{}}, nil
}

func modFlag(code uint16) uint64 {
	switch code {
	case keys.KeyLeftShift, keys.KeyRightShift:
		return flagShift
	case keys.KeyLeftCtrl, keys.KeyRightCtrl:
		return flagControl
	case keys.KeyLeftAlt, keys.KeyRightAlt:
		return flagOption
	case keys.KeyLeftMeta, keys.KeyRightMeta:
		return flagCommand
	}
	return 0
}

func (m *macInjector) recalcFlags() {
	m.flags = 0
	for k := range m.held {
		m.flags |= modFlag(k)
	}
}

func (m *macInjector) Key(code uint16, value int) {
	if nx, ok := keys.MacMedia(code); ok {
		if value != 2 {
			C.nkMedia(C.int(nx), C.int(b2i(value == 1)))
		}
		return
	}
	vk, ok := keys.Mac(code)
	if !ok {
		return
	}
	if modFlag(code) != 0 {
		if value == 1 {
			m.held[code] = true
		} else if value == 0 {
			delete(m.held, code)
		}
		m.recalcFlags()
	}
	C.nkKey(C.int(vk), C.int(b2i(value != 0)), C.ulonglong(m.flags))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (m *macInjector) Move(dx, dy int32) {
	C.nkMove(C.int(dx), C.int(dy), C.int(m.buttons), C.ulonglong(m.flags))
}

func (m *macInjector) Button(code uint16, down bool) {
	which := -1
	bit := 0
	switch code {
	case keys.BtnLeft:
		which, bit = 0, 1
	case keys.BtnRight:
		which, bit = 1, 2
	case keys.BtnMiddle:
		which, bit = 2, 4
	case keys.BtnSide, keys.BtnBack:
		which, bit = 3, 4
	case keys.BtnExtra, keys.BtnForward:
		which, bit = 4, 4
	default:
		return
	}
	if down {
		m.buttons |= bit
		now := time.Now()
		if which == m.lastBtn && now.Sub(m.lastClick) < 400*time.Millisecond {
			m.clicks++
		} else {
			m.clicks = 1
		}
		m.lastBtn, m.lastClick = which, now
	} else {
		m.buttons &^= bit
	}
	C.nkButton(C.int(which), C.int(b2i(down)), C.int(m.clicks), C.ulonglong(m.flags))
}

func (m *macInjector) Wheel(v, h int32) {
	m.remV += v
	m.remH += h
	lv, lh := m.remV/120, m.remH/120
	m.remV -= lv * 120
	m.remH -= lh * 120
	if lv != 0 || lh != 0 {
		C.nkScroll(C.int(lv), C.int(-lh))
	}
}

func (m *macInjector) Close() {}
