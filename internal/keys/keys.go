// Package keys holds Linux evdev key codes and maps them to other platforms.
package keys

// Selected Linux evdev codes (linux/input-event-codes.h).
const (
	KeyEsc        = 1
	KeyLeftCtrl   = 29
	KeyLeftShift  = 42
	KeyRightShift = 54
	KeyLeftAlt    = 56
	KeyCapsLock   = 58
	KeyRightCtrl  = 97
	KeyRightAlt   = 100
	KeyLeftMeta   = 125
	KeyRightMeta  = 126

	BtnLeft    = 0x110
	BtnRight   = 0x111
	BtnMiddle  = 0x112
	BtnSide    = 0x113
	BtnExtra   = 0x114
	BtnForward = 0x115
	BtnBack    = 0x116
	BtnTask    = 0x117
)

// Canonical maps right-hand modifiers to left-hand ones (for hotkey matching).
func Canonical(c uint16) uint16 {
	switch c {
	case KeyRightCtrl:
		return KeyLeftCtrl
	case KeyRightShift:
		return KeyLeftShift
	case KeyRightAlt:
		return KeyLeftAlt
	case KeyRightMeta:
		return KeyLeftMeta
	}
	return c
}

// SwapAltMeta swaps Alt and Meta (Windows/Command) keys.
func SwapAltMeta(c uint16) uint16 {
	switch c {
	case KeyLeftAlt:
		return KeyLeftMeta
	case KeyLeftMeta:
		return KeyLeftAlt
	case KeyRightAlt:
		return KeyRightMeta
	case KeyRightMeta:
		return KeyRightAlt
	}
	return c
}

// WinKey describes how to inject a key on Windows.
// If VK != 0 the key is sent as a virtual key, else as a set-1 scan code.
type WinKey struct {
	Scan     uint16
	Extended bool
	VK       uint16
}

// Windows returns the Windows injection info for an evdev code.
func Windows(c uint16) (WinKey, bool) {
	if c >= 1 && c <= 83 && c != 84 {
		return WinKey{Scan: c}, true
	}
	k, ok := winTable[c]
	return k, ok
}

var winTable = map[uint16]WinKey{
	85:  {Scan: 0x76},                 // ZENKAKUHANKAKU
	86:  {Scan: 0x56},                 // 102ND
	87:  {Scan: 0x57},                 // F11
	88:  {Scan: 0x58},                 // F12
	89:  {Scan: 0x73},                 // RO
	92:  {Scan: 0x79},                 // HENKAN
	93:  {Scan: 0x70},                 // KATAKANAHIRAGANA
	94:  {Scan: 0x7B},                 // MUHENKAN
	96:  {Scan: 0x1C, Extended: true}, // KPENTER
	97:  {Scan: 0x1D, Extended: true}, // RIGHTCTRL
	98:  {Scan: 0x35, Extended: true}, // KPSLASH
	99:  {Scan: 0x37, Extended: true}, // SYSRQ / PrintScreen
	100: {Scan: 0x38, Extended: true}, // RIGHTALT
	102: {Scan: 0x47, Extended: true}, // HOME
	103: {Scan: 0x48, Extended: true}, // UP
	104: {Scan: 0x49, Extended: true}, // PAGEUP
	105: {Scan: 0x4B, Extended: true}, // LEFT
	106: {Scan: 0x4D, Extended: true}, // RIGHT
	107: {Scan: 0x4F, Extended: true}, // END
	108: {Scan: 0x50, Extended: true}, // DOWN
	109: {Scan: 0x51, Extended: true}, // PAGEDOWN
	110: {Scan: 0x52, Extended: true}, // INSERT
	111: {Scan: 0x53, Extended: true}, // DELETE
	113: {VK: 0xAD, Extended: true},   // MUTE
	114: {VK: 0xAE, Extended: true},   // VOLUMEDOWN
	115: {VK: 0xAF, Extended: true},   // VOLUMEUP
	117: {Scan: 0x59},                 // KPEQUAL
	119: {VK: 0x13},                   // PAUSE
	121: {Scan: 0x7E},                 // KPCOMMA
	122: {VK: 0x15},                   // HANGEUL
	123: {VK: 0x19},                   // HANJA
	124: {Scan: 0x7D},                 // YEN
	125: {Scan: 0x5B, Extended: true}, // LEFTMETA
	126: {Scan: 0x5C, Extended: true}, // RIGHTMETA
	127: {Scan: 0x5D, Extended: true}, // COMPOSE / Menu
	128: {VK: 0xA9, Extended: true},   // STOP (browser)
	140: {VK: 0xB7, Extended: true},   // CALC
	142: {VK: 0x5F},                   // SLEEP
	155: {VK: 0xB4, Extended: true},   // MAIL
	156: {VK: 0xAB, Extended: true},   // BOOKMARKS
	157: {VK: 0xB6, Extended: true},   // COMPUTER
	158: {VK: 0xA6, Extended: true},   // BACK
	159: {VK: 0xA7, Extended: true},   // FORWARD
	163: {VK: 0xB0, Extended: true},   // NEXTSONG
	164: {VK: 0xB3, Extended: true},   // PLAYPAUSE
	165: {VK: 0xB1, Extended: true},   // PREVIOUSSONG
	166: {VK: 0xB2, Extended: true},   // STOPCD
	172: {VK: 0xAC, Extended: true},   // HOMEPAGE
	173: {VK: 0xA8, Extended: true},   // REFRESH
	183: {VK: 0x7C},                   // F13
	184: {VK: 0x7D},
	185: {VK: 0x7E},
	186: {VK: 0x7F},
	187: {VK: 0x80},
	188: {VK: 0x81},
	189: {VK: 0x82},
	190: {VK: 0x83},
	191: {VK: 0x84},
	192: {VK: 0x85},
	193: {VK: 0x86},
	194: {VK: 0x87},                 // F24
	217: {VK: 0xAA, Extended: true}, // SEARCH
}

// Mac media keys (NX_KEYTYPE_*), sent as system-defined events.
const (
	NXSoundUp   = 0
	NXSoundDown = 1
	NXMute      = 7
	NXPlay      = 16
	NXNext      = 17
	NXPrevious  = 18
)

// MacMedia returns the NX key type for media keys.
func MacMedia(c uint16) (int, bool) {
	switch c {
	case 113:
		return NXMute, true
	case 114:
		return NXSoundDown, true
	case 115:
		return NXSoundUp, true
	case 163:
		return NXNext, true
	case 164:
		return NXPlay, true
	case 165:
		return NXPrevious, true
	}
	return 0, false
}

// Mac returns the macOS virtual key code (kVK_*) for an evdev code.
func Mac(c uint16) (uint16, bool) {
	k, ok := macTable[c]
	return k, ok
}

var macTable = map[uint16]uint16{
	1: 0x35,                                                                                    // ESC
	2: 0x12, 3: 0x13, 4: 0x14, 5: 0x15, 6: 0x17, 7: 0x16, 8: 0x1A, 9: 0x1C, 10: 0x19, 11: 0x1D, // 1..0
	12: 0x1B,                                                                                           // MINUS
	13: 0x18,                                                                                           // EQUAL
	14: 0x33,                                                                                           // BACKSPACE
	15: 0x30,                                                                                           // TAB
	16: 0x0C, 17: 0x0D, 18: 0x0E, 19: 0x0F, 20: 0x11, 21: 0x10, 22: 0x20, 23: 0x22, 24: 0x1F, 25: 0x23, // Q..P
	26: 0x21,                                                                                 // [
	27: 0x1E,                                                                                 // ]
	28: 0x24,                                                                                 // ENTER
	29: 0x3B,                                                                                 // LEFTCTRL
	30: 0x00, 31: 0x01, 32: 0x02, 33: 0x03, 34: 0x05, 35: 0x04, 36: 0x26, 37: 0x28, 38: 0x25, // A..L
	39: 0x29,                                                             // ;
	40: 0x27,                                                             // '
	41: 0x32,                                                             // `
	42: 0x38,                                                             // LEFTSHIFT
	43: 0x2A,                                                             // backslash
	44: 0x06, 45: 0x07, 46: 0x08, 47: 0x09, 48: 0x0B, 49: 0x2D, 50: 0x2E, // Z..M
	51: 0x2B,                                                                                           // ,
	52: 0x2F,                                                                                           // .
	53: 0x2C,                                                                                           // /
	54: 0x3C,                                                                                           // RIGHTSHIFT
	55: 0x43,                                                                                           // KP*
	56: 0x3A,                                                                                           // LEFTALT -> Option
	57: 0x31,                                                                                           // SPACE
	58: 0x39,                                                                                           // CAPSLOCK
	59: 0x7A, 60: 0x78, 61: 0x63, 62: 0x76, 63: 0x60, 64: 0x61, 65: 0x62, 66: 0x64, 67: 0x65, 68: 0x6D, // F1..F10
	69: 0x47,                     // NUMLOCK -> Clear
	70: 0x6B,                     // SCROLLLOCK -> F14
	71: 0x59, 72: 0x5B, 73: 0x5C, // KP7 KP8 KP9
	74: 0x4E,                     // KP-
	75: 0x56, 76: 0x57, 77: 0x58, // KP4 KP5 KP6
	78: 0x45,                     // KP+
	79: 0x53, 80: 0x54, 81: 0x55, // KP1 KP2 KP3
	82:  0x52,                                                                              // KP0
	83:  0x41,                                                                              // KP.
	86:  0x0A,                                                                              // 102ND (ISO section)
	87:  0x67,                                                                              // F11
	88:  0x6F,                                                                              // F12
	89:  0x5E,                                                                              // RO
	96:  0x4C,                                                                              // KPENTER
	97:  0x3E,                                                                              // RIGHTCTRL
	98:  0x4B,                                                                              // KP/
	99:  0x69,                                                                              // SYSRQ -> F13
	100: 0x3D,                                                                              // RIGHTALT
	102: 0x73,                                                                              // HOME
	103: 0x7E,                                                                              // UP
	104: 0x74,                                                                              // PAGEUP
	105: 0x7B,                                                                              // LEFT
	106: 0x7C,                                                                              // RIGHT
	107: 0x77,                                                                              // END
	108: 0x7D,                                                                              // DOWN
	109: 0x79,                                                                              // PAGEDOWN
	110: 0x72,                                                                              // INSERT -> Help
	111: 0x75,                                                                              // DELETE
	117: 0x51,                                                                              // KP=
	119: 0x71,                                                                              // PAUSE -> F15
	121: 0x5F,                                                                              // KPCOMMA
	124: 0x5D,                                                                              // YEN
	125: 0x37,                                                                              // LEFTMETA -> Command
	126: 0x36,                                                                              // RIGHTMETA -> Right Command
	127: 0x6E,                                                                              // COMPOSE -> context menu
	183: 0x69, 184: 0x6B, 185: 0x71, 186: 0x6A, 187: 0x40, 188: 0x4F, 189: 0x50, 190: 0x5A, // F13..F20
}
