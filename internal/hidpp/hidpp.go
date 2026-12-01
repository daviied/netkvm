// Package hidpp speaks Logitech HID++ 2.0 to mice and keyboards (through a
// Unifying/Bolt receiver or directly) to read and change their settings.
package hidpp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	ReportShort = 0x10
	ReportLong  = 0x11
	SwID        = 0x0B // our software id; the kernel uses 0x01
)

// Feature ids.
const (
	FRoot           = 0x0000
	FFeatureSet     = 0x0001
	FFwVersion      = 0x0003
	FName           = 0x0005
	FBattery        = 0x1000
	FUnifiedBattery = 0x1004
	FBacklight2     = 0x1982
	FReprog         = 0x1B04
	FSmartShift     = 0x2110
	FSmartShiftEnh  = 0x2111
	FHiResWheel     = 0x2121
	FThumbWheel     = 0x2150
	FDPI            = 0x2201
	FFnInversion    = 0x40A0
	FFnInversionNew = 0x40A2
	FFnInversionK   = 0x40A3
)

// Transport sends one HID++ 2.0 request and returns the 16 reply bytes.
type Transport interface {
	Request(dev, featIdx, fn byte, params ...byte) ([]byte, error)
}

// Error is a HID++ error reply. V1 = HID++ 1.0 (receiver) error.
type Error struct {
	Code byte
	V1   bool
}

// HID++ 1.0 error codes a receiver returns for a paired device slot.
const (
	ErrV1ConnectFail = 0x04 // paired, but asleep or connected elsewhere
	ErrV1Unknown     = 0x08
	ErrV1Resource    = 0x09 // nothing paired in this slot
)

var errNamesV1 = map[byte]string{1: "invalid sub id", 2: "invalid address", 3: "invalid value", 4: "device not connected",
	5: "too many devices", 6: "already exists", 7: "busy", 8: "unknown device", 9: "no device", 10: "request unavailable",
	11: "invalid parameter", 12: "wrong PIN"}

// Asleep reports whether err means a paired device is not connected now.
func Asleep(err error) bool {
	var e Error
	return errors.As(err, &e) && e.V1 && e.Code == ErrV1ConnectFail
}

var errNames = map[byte]string{1: "unknown", 2: "invalid argument", 3: "out of range", 4: "hardware error",
	5: "logitech internal", 6: "invalid feature index", 7: "invalid function", 8: "busy", 9: "unsupported"}

func (e Error) Error() string {
	names := errNames
	if e.V1 {
		names = errNamesV1
	}
	if n, ok := names[e.Code]; ok {
		return "HID++ error: " + n
	}
	return fmt.Sprintf("HID++ error %d", e.Code)
}

var ErrNoFeature = errors.New("feature not supported")

// Device is one HID++ 2.0 device.
type Device struct {
	T     Transport
	Index byte

	mu    sync.Mutex
	feats map[uint16]byte // feature id -> index (0 = absent)
}

func NewDevice(t Transport, idx byte) *Device {
	return &Device{T: t, Index: idx, feats: map[uint16]byte{}}
}

// Ping checks that the device is online and speaks HID++ 2.0.
func (d *Device) Ping() error {
	r, err := d.T.Request(d.Index, 0, 1, 0, 0, 0x5A)
	if err != nil {
		return err
	}
	if r[0] < 2 {
		return errors.New("HID++ 1.0 device")
	}
	return nil
}

// FeatureIndex looks up (and caches) a feature's index.
func (d *Device) FeatureIndex(id uint16) (byte, error) {
	d.mu.Lock()
	idx, ok := d.feats[id]
	d.mu.Unlock()
	if ok {
		if idx == 0 {
			return 0, ErrNoFeature
		}
		return idx, nil
	}
	r, err := d.T.Request(d.Index, 0, 0, byte(id>>8), byte(id))
	if err != nil {
		return 0, err
	}
	d.mu.Lock()
	d.feats[id] = r[0]
	d.mu.Unlock()
	if r[0] == 0 {
		return 0, ErrNoFeature
	}
	return r[0], nil
}

func (d *Device) Has(id uint16) bool {
	_, err := d.FeatureIndex(id)
	return err == nil
}

// Call runs function fn of feature id.
func (d *Device) Call(id uint16, fn byte, params ...byte) ([]byte, error) {
	idx, err := d.FeatureIndex(id)
	if err != nil {
		return nil, err
	}
	return d.T.Request(d.Index, idx, fn, params...)
}

// ResetCache forgets feature indexes (after the device reconnects).
func (d *Device) ResetCache() {
	d.mu.Lock()
	d.feats = map[uint16]byte{}
	d.mu.Unlock()
}

// ---- device info ----

var kinds = []string{"keyboard", "remote", "numpad", "mouse", "touchpad", "trackball", "presenter", "receiver"}

func (d *Device) Name() (string, error) {
	r, err := d.Call(FName, 0)
	if err != nil {
		return "", err
	}
	n := int(r[0])
	var sb strings.Builder
	for sb.Len() < n {
		p, err := d.Call(FName, 1, byte(sb.Len()))
		if err != nil {
			return "", err
		}
		chunk := strings.TrimRight(string(p), "\x00")
		if chunk == "" {
			break
		}
		if rem := n - sb.Len(); len(chunk) > rem {
			chunk = chunk[:rem]
		}
		sb.WriteString(chunk)
	}
	return sb.String(), nil
}

func (d *Device) Kind() string {
	r, err := d.Call(FName, 2)
	if err != nil || int(r[0]) >= len(kinds) {
		return "unknown"
	}
	return kinds[r[0]]
}

func (d *Device) Firmware() string {
	r, err := d.Call(FFwVersion, 0)
	if err != nil {
		return ""
	}
	for i := 0; i < int(r[0]); i++ {
		f, err := d.Call(FFwVersion, 1, byte(i))
		if err != nil || f[0] != 0 { // 0 = main application
			continue
		}
		return fmt.Sprintf("%s %02X.%02X.B%04X", strings.TrimSpace(string(f[1:4])), f[4], f[5], binary.BigEndian.Uint16(f[6:]))
	}
	return ""
}

type Battery struct {
	Percent  int    `json:"percent"`
	Charging bool   `json:"charging"`
	Status   string `json:"status"`
}

func (d *Device) Battery() (*Battery, error) {
	if r, err := d.Call(FUnifiedBattery, 1); err == nil {
		st := []string{"discharging", "charging", "charging slowly", "full", "error"}
		b := &Battery{Percent: int(r[0])}
		if int(r[2]) < len(st) {
			b.Status = st[r[2]]
		}
		b.Charging = r[2] == 1 || r[2] == 2
		return b, nil
	}
	r, err := d.Call(FBattery, 0)
	if err != nil {
		return nil, err
	}
	st := []string{"discharging", "charging", "almost full", "full", "charging slowly", "invalid battery", "thermal error"}
	b := &Battery{Percent: int(r[0])}
	if int(r[2]) < len(st) {
		b.Status = st[r[2]]
	}
	b.Charging = r[2] == 1 || r[2] == 2 || r[2] == 4
	return b, nil
}

// ---- pointer ----

type DPIInfo struct {
	Current int   `json:"current"`
	Default int   `json:"default"`
	Choices []int `json:"choices"`
}

func (d *Device) DPI() (*DPIInfo, error) {
	r, err := d.Call(FDPI, 2, 0)
	if err != nil {
		return nil, err
	}
	info := &DPIInfo{Current: int(binary.BigEndian.Uint16(r[1:])), Default: int(binary.BigEndian.Uint16(r[3:]))}
	l, err := d.Call(FDPI, 1, 0)
	if err != nil {
		return info, nil
	}
	var vals []int
	for i := 1; i+1 < len(l); i += 2 {
		v := int(binary.BigEndian.Uint16(l[i:]))
		if v == 0 {
			break
		}
		if v >= 0xE000 && len(vals) > 0 && i+3 < len(l) { // range: prev..next in steps
			step := v & 0x1FFF
			end := int(binary.BigEndian.Uint16(l[i+2:]))
			for x := vals[len(vals)-1] + step; step > 0 && x <= end; x += step {
				vals = append(vals, x)
			}
			i += 2
			continue
		}
		vals = append(vals, v)
	}
	info.Choices = vals
	return info, nil
}

func (d *Device) SetDPI(dpi int) error {
	_, err := d.Call(FDPI, 3, 0, byte(dpi>>8), byte(dpi))
	return err
}

// SmartShift: Mode 1 = free spin, 2 = ratchet. Threshold 1-50 switches to
// free spin when the wheel turns fast; 255 = SmartShift off.
type SmartShift struct {
	Mode      int  `json:"mode"`
	Threshold int  `json:"threshold"`
	Torque    int  `json:"torque,omitempty"`
	Enhanced  bool `json:"enhanced"`
}

func (d *Device) SmartShift() (*SmartShift, error) {
	if r, err := d.Call(FSmartShiftEnh, 1); err == nil {
		return &SmartShift{Mode: int(r[0]), Threshold: int(r[1]), Torque: int(r[2]), Enhanced: true}, nil
	}
	r, err := d.Call(FSmartShift, 0)
	if err != nil {
		return nil, err
	}
	return &SmartShift{Mode: int(r[0]), Threshold: int(r[1])}, nil
}

func (d *Device) SetSmartShift(mode, threshold int) error {
	if d.Has(FSmartShiftEnh) {
		_, err := d.Call(FSmartShiftEnh, 2, byte(mode), byte(threshold), 0)
		return err
	}
	_, err := d.Call(FSmartShift, 1, byte(mode), byte(threshold), 0)
	return err
}

// WheelInvert reads the scroll direction bit of the hi-res wheel.
func (d *Device) WheelInvert() (bool, error) {
	r, err := d.Call(FHiResWheel, 1)
	if err != nil {
		return false, err
	}
	return r[0]&0x04 != 0, nil
}

func (d *Device) SetWheelInvert(on bool) error {
	r, err := d.Call(FHiResWheel, 1)
	if err != nil {
		return err
	}
	m := r[0] &^ 0x04
	if on {
		m |= 0x04
	}
	_, err = d.Call(FHiResWheel, 2, m)
	return err
}

func (d *Device) ThumbInvert() (bool, error) {
	r, err := d.Call(FThumbWheel, 1)
	if err != nil {
		return false, err
	}
	return r[1]&0x01 != 0, nil
}

func (d *Device) SetThumbInvert(on bool) error {
	v := byte(0)
	if on {
		v = 1
	}
	_, err := d.Call(FThumbWheel, 2, 0, v)
	return err
}

// ---- keyboard ----

// Backlight: Mode 0xFF = off, 1 = automatic (light sensor), 3 = manual level.
type Backlight struct {
	Mode   int  `json:"mode"`
	Level  int  `json:"level"`
	Levels int  `json:"levels"`
	Auto   bool `json:"auto_supported"`
	Manual bool `json:"manual_supported"`
	raw    []byte
}

func (d *Device) Backlight() (*Backlight, error) {
	r, err := d.Call(FBacklight2, 0)
	if err != nil {
		return nil, err
	}
	b := &Backlight{raw: r, Auto: r[2]&0x08 != 0, Manual: r[2]&0x20 != 0, Level: int(r[5])}
	if r[0] == 0 {
		b.Mode = 0xFF
	} else {
		b.Mode = int(r[1]>>3) & 0x03
	}
	if l, err := d.Call(FBacklight2, 2); err == nil {
		b.Levels = int(l[0])
	}
	return b, nil
}

func (d *Device) SetBacklight(mode, level int) error {
	cur, err := d.Backlight()
	if err != nil {
		return err
	}
	r := cur.raw
	enabled := byte(1)
	opts := r[1]
	if mode == 0xFF {
		enabled = 0
	} else {
		opts = (opts & 0x07) | byte(mode&0x03)<<3
	}
	if mode != 3 {
		level = 0
	}
	// enabled, options, effect (0xFF = unchanged), level, 3 x u16 LE durations
	_, err = d.Call(FBacklight2, 1, enabled, opts, 0xFF, byte(level), r[6], r[7], r[8], r[9], r[10], r[11])
	return err
}

// FnSwap reports whether F1-F12 send F-keys without holding Fn.
func (d *Device) FnSwap() (bool, error) {
	switch {
	case d.Has(FFnInversionK):
		r, err := d.Call(FFnInversionK, 0, 0xFF)
		if err != nil {
			return false, err
		}
		return r[1]&1 != 0, nil
	case d.Has(FFnInversionNew):
		r, err := d.Call(FFnInversionNew, 0)
		if err != nil {
			return false, err
		}
		return r[0]&1 != 0, nil
	default:
		r, err := d.Call(FFnInversion, 0)
		if err != nil {
			return false, err
		}
		return r[0]&1 != 0, nil
	}
}

func (d *Device) SetFnSwap(on bool) error {
	v := byte(0)
	if on {
		v = 1
	}
	var err error
	switch {
	case d.Has(FFnInversionK):
		_, err = d.Call(FFnInversionK, 1, 0xFF, v)
	case d.Has(FFnInversionNew):
		_, err = d.Call(FFnInversionNew, 1, v)
	default:
		_, err = d.Call(FFnInversion, 1, v)
	}
	return err
}

// ---- buttons ----

type Control struct {
	CID        uint16 `json:"cid"`
	Name       string `json:"name"`
	Divertable bool   `json:"divertable"`
	RawXY      bool   `json:"raw_xy"`
}

var controlNames = map[uint16]string{
	0x0050: "Left click", 0x0051: "Right click", 0x0052: "Middle button", 0x0053: "Back",
	0x0056: "Forward", 0x005B: "Scroll left", 0x005D: "Scroll right", 0x00C3: "Gesture button",
	0x00C4: "Wheel mode (SmartShift) button", 0x00D7: "Virtual gesture button", 0x00FD: "DPI button",
	0x01A0: "Top button", 0x00D0: "App switch",
}

func ControlName(cid uint16) string {
	if n, ok := controlNames[cid]; ok {
		return n
	}
	return fmt.Sprintf("Control 0x%04X", cid)
}

func (d *Device) Controls() ([]Control, error) {
	r, err := d.Call(FReprog, 0)
	if err != nil {
		return nil, err
	}
	var out []Control
	for i := 0; i < int(r[0]); i++ {
		c, err := d.Call(FReprog, 1, byte(i))
		if err != nil {
			return out, err
		}
		cid := binary.BigEndian.Uint16(c)
		flags := uint16(c[4]) | uint16(c[8])<<8
		out = append(out, Control{CID: cid, Name: ControlName(cid),
			Divertable: flags&0x20 != 0, RawXY: flags&0x100 != 0})
	}
	return out, nil
}

// SetDivert sends a control's presses to the host (HID++ events) instead of
// its normal function. rawXY also diverts mouse movement while it is held.
func (d *Device) SetDivert(cid uint16, divert, rawXY bool) error {
	f := byte(0x02 | 0x20) // dvalid | rvalid
	if divert {
		f |= 0x01
	}
	if rawXY {
		f |= 0x10
	}
	_, err := d.Call(FReprog, 3, byte(cid>>8), byte(cid), f, 0, 0)
	return err
}
