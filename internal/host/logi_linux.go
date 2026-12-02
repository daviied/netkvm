//go:build linux

package host

import (
	"encoding/binary"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daviied/netkvm/internal/hidpp"
	"github.com/daviied/netkvm/internal/proto"
)

// Logitech HID++ support: reads and changes mouse/keyboard settings (like
// Logi Options) and runs remapped buttons and gestures on the host.

const cidGesture = 0x00C3

var gestureKeys = []string{"gesture_tap", "gesture_up", "gesture_down", "gesture_left", "gesture_right"}

type logiMgr struct {
	h     *Hub
	mu    sync.Mutex
	nodes map[string]*logiNode // by hidraw path
	kick  chan struct{}
	now   chan struct{} // like kick, without the settle delay

	idleDark atomic.Bool // some backlight is off for idleness
}

type logiNode struct {
	n      hidpp.Node
	t      *hidpp.Hidraw
	devs   map[byte]*logiDev
	asleep map[byte]bool
}

type logiDev struct {
	node      *logiNode
	d         *hidpp.Device
	idx       byte
	online    bool
	probe     bool // (re)read and apply settings on the next pass
	lastTry   time.Time
	name      string
	kind      string
	fw        string
	backlight bool    // has BACKLIGHT2
	dark      bool    // backlight turned off because the owner sleeps
	restore   *[2]int // backlight mode, level to restore after dark
	idle      bool    // dark wanted only because of no input
	idleOff   bool    // backlight is off because of no input
	reprog    byte    // feature index of REPROG_CONTROLS_V4 (0 = none)
	wds       byte    // feature index of wireless device status (0 = none)
	controls  []hidpp.Control
	held      map[uint16]bool
	gesture   bool // gesture button down
	gx, gy    int
	downActs  map[uint16]LogiAction
	cache     *LogiInfo
	cacheTime time.Time
}

func (h *Hub) StartLogitech() {
	m := &logiMgr{h: h, nodes: map[string]*logiNode{}, kick: make(chan struct{}, 1), now: make(chan struct{}, 1)}
	h.logi = m
	go m.run()
}

func (m *logiMgr) poke() {
	if m == nil {
		return
	}
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// wake runs a pass now (input after an idle-dark period).
func (m *logiMgr) wake() {
	select {
	case m.now <- struct{}{}:
	default:
	}
}

func (m *logiMgr) run() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		m.pass()
		select {
		case <-t.C:
		case <-m.now:
		case <-m.kick:
			time.Sleep(300 * time.Millisecond) // let a waking device settle
		}
	}
}

func (m *logiMgr) pass() {
	found := map[string]hidpp.Node{}
	for _, n := range hidpp.FindNodes() {
		found[n.Path] = n
	}
	m.mu.Lock()
	for p, ln := range m.nodes {
		select {
		case <-ln.t.Done():
			delete(m.nodes, p)
			continue
		default:
		}
		if _, ok := found[p]; !ok {
			ln.t.Close()
			delete(m.nodes, p)
		}
	}
	var nodes []*logiNode
	for p, n := range found {
		ln := m.nodes[p]
		if ln == nil {
			t, err := hidpp.OpenHidraw(p)
			if err != nil {
				continue
			}
			ln = &logiNode{n: n, t: t, devs: map[byte]*logiDev{}, asleep: map[byte]bool{}}
			t.OnEvent = func(msg []byte) { m.onEvent(ln, msg) }
			m.nodes[p] = ln
			if n.Receiver {
				go enableNotifications(t)
			}
		}
		nodes = append(nodes, ln)
	}
	m.mu.Unlock()

	for _, ln := range nodes {
		idxs := []byte{0xFF}
		if ln.n.Receiver {
			idxs = []byte{1, 2, 3, 4, 5, 6}
		}
		for _, i := range idxs {
			m.mu.Lock()
			ld := ln.devs[i]
			if ld == nil {
				ld = &logiDev{node: ln, idx: i, d: hidpp.NewDevice(ln.t, i), probe: true}
				ln.devs[i] = ld
			}
			due := ld.probe || (!ld.online && time.Since(ld.lastTry) > 30*time.Second)
			if due {
				ld.probe = false
				ld.lastTry = time.Now()
			}
			online, bl := ld.online, ld.backlight
			m.mu.Unlock()
			if due {
				m.probe(ld)
			} else if online && bl {
				m.syncDark(ld, false)
			}
		}
	}
	// plain USB keyboards (receivers are handled above over HID++)
	skip := map[string]bool{}
	for _, ln := range nodes {
		skip[ln.n.BusID] = true
	}
	m.h.usbIdleAny.Store(m.h.syncUSBDark(skip))
}

// enableNotifications asks a receiver to report device (dis)connections.
func enableNotifications(t *hidpp.Hidraw) {
	r, err := t.Register(0xFF, 0x81, 0x00)
	if err != nil {
		return
	}
	t.Register(0xFF, 0x80, 0x00, r[0], r[1]|0x09, r[2]) // wireless + software present
}

func (m *logiMgr) probe(ld *logiDev) {
	d := ld.d
	d.ResetCache()
	err := d.Ping()
	m.mu.Lock()
	ld.node.asleep[ld.idx] = hidpp.Asleep(err)
	m.mu.Unlock()
	if err != nil {
		m.setOnline(ld, false)
		return
	}
	name, err := d.Name()
	if err != nil || name == "" {
		m.setOnline(ld, false)
		return
	}
	kind, fw := d.Kind(), d.Firmware()
	backlight := d.Has(hidpp.FBacklight2)
	reprog, _ := d.FeatureIndex(hidpp.FReprog)
	wds, _ := d.FeatureIndex(0x1D4B)
	var ctl []hidpp.Control
	if reprog != 0 {
		ctl, _ = d.Controls()
	}
	m.mu.Lock()
	first := !ld.online || ld.name != name
	ld.name, ld.kind, ld.fw, ld.reprog, ld.wds, ld.controls = name, kind, fw, reprog, wds, ctl
	ld.backlight, ld.dark = backlight, false
	ld.online, ld.cache = true, nil
	ld.held, ld.downActs, ld.gesture = map[uint16]bool{}, map[uint16]LogiAction{}, false
	m.mu.Unlock()
	if first {
		logf("logitech: %s (%s) online on %s slot %d", name, kind, filepath.Base(ld.node.n.Path), ld.idx)
	}
	if err := m.apply(ld); err != nil {
		logf("logitech: %s: %v", name, err)
	}
	if backlight {
		m.syncDark(ld, true)
	}
}

// darkReason says why a keyboard's backlight should be off now ("" = on).
func (m *logiMgr) darkReason(ld *logiDev, _ string) string {
	return m.h.darkReason(ld.node.n.BusID)
}

// syncDark turns the backlight off while the owning computer sleeps, has its
// screen off, or no input came for the idle time; it restores it after.
// force = the device just connected.
func (m *logiMgr) syncDark(ld *logiDev, force bool) {
	m.mu.Lock()
	cur, name, wasIdle := ld.dark, ld.name, ld.idleOff
	m.mu.Unlock()
	reason := m.darkReason(ld, name)
	want := reason != ""
	m.mu.Lock()
	ld.idle = reason == "idle"
	m.mu.Unlock()
	m.updateIdleFlag()
	if want == cur && !(force && want) {
		return
	}
	d := ld.d
	if want {
		m.mu.Lock()
		needRead := ld.restore == nil
		m.mu.Unlock()
		if needRead {
			if b, err := d.Backlight(); err == nil && b.Mode != 0xFF {
				m.mu.Lock()
				ld.restore = &[2]int{b.Mode, b.Level}
				m.mu.Unlock()
			}
		}
		if err := d.SetBacklight(0xFF, 0); err != nil {
			logf("logitech: %s: backlight off: %v", name, err)
			return
		}
		if !cur && reason != "idle" {
			logf("logitech: %s: backlight off (%s)", name, reason)
		}
	} else {
		c := m.cfgFor(name)
		mode, level := 1, 0 // automatic if nothing is known
		m.mu.Lock()
		if c.BacklightMode != 0 {
			mode, level = c.BacklightMode, c.BacklightLevel
		} else if ld.restore != nil {
			mode, level = ld.restore[0], ld.restore[1]
		}
		m.mu.Unlock()
		if err := d.SetBacklight(mode, level); err != nil {
			logf("logitech: %s: backlight restore: %v", name, err)
			return
		}
		if !wasIdle {
			logf("logitech: %s: backlight restored", name)
		}
	}
	m.mu.Lock()
	ld.dark, ld.cache = want, nil
	ld.idleOff = want && reason == "idle"
	if !want {
		ld.restore = nil
	}
	m.mu.Unlock()
}

// updateIdleFlag tells the input path whether a touch must wake a backlight.
func (m *logiMgr) updateIdleFlag() {
	m.mu.Lock()
	defer m.mu.Unlock()
	any := false
	for _, ln := range m.nodes {
		for _, ld := range ln.devs {
			any = any || ld.idle
		}
	}
	m.idleDark.Store(any)
}

func (m *logiMgr) setOnline(ld *logiDev, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ld.online && !on {
		logf("logitech: %s offline", ld.name)
	}
	ld.online = on
	ld.cache = nil
}

func (m *logiMgr) cfgFor(name string) *LogiCfg {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	c := m.h.cfg.Logitech[name]
	if c == nil {
		return &LogiCfg{}
	}
	cp := *c
	cp.Buttons = map[string]LogiAction{}
	for k, v := range c.Buttons {
		cp.Buttons[k] = v
	}
	return &cp
}

func hasGestures(c *LogiCfg) bool {
	for _, k := range gestureKeys {
		if c.Buttons[k].Type != "" {
			return true
		}
	}
	return false
}

func cidKey(cid uint16) string { return fmt.Sprintf("%04X", cid) }

// apply writes the saved settings to the device.
func (m *logiMgr) apply(ld *logiDev) error {
	c := m.cfgFor(ld.name)
	d := ld.d
	var errs []string
	try := func(what string, err error) {
		if err != nil && err != hidpp.ErrNoFeature {
			errs = append(errs, what+": "+err.Error())
		}
	}
	if c.DPI > 0 && d.Has(hidpp.FDPI) {
		try("dpi", d.SetDPI(c.DPI))
	}
	if c.SmartShiftMode > 0 && (d.Has(hidpp.FSmartShift) || d.Has(hidpp.FSmartShiftEnh)) {
		try("smartshift", d.SetSmartShift(c.SmartShiftMode, c.SmartShiftThr))
	}
	if c.WheelInvert != nil && d.Has(hidpp.FHiResWheel) {
		try("wheel", d.SetWheelInvert(*c.WheelInvert))
	}
	if c.ThumbInvert != nil && d.Has(hidpp.FThumbWheel) {
		try("thumb wheel", d.SetThumbInvert(*c.ThumbInvert))
	}
	if c.BacklightMode != 0 && d.Has(hidpp.FBacklight2) && m.darkReason(ld, ld.name) == "" {
		try("backlight", d.SetBacklight(c.BacklightMode, c.BacklightLevel))
	}
	if c.FnSwap != nil && (d.Has(hidpp.FFnInversion) || d.Has(hidpp.FFnInversionNew) || d.Has(hidpp.FFnInversionK)) {
		try("fn keys", d.SetFnSwap(*c.FnSwap))
	}
	m.mu.Lock()
	ctl := ld.controls
	m.mu.Unlock()
	gest := hasGestures(c)
	for _, ct := range ctl {
		if !ct.Divertable {
			continue
		}
		want := c.Buttons[cidKey(ct.CID)].Type != ""
		raw := false
		if ct.CID == cidGesture && gest {
			want, raw = true, ct.RawXY
		}
		try("button "+ct.Name, d.SetDivert(ct.CID, want, raw))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// onEvent runs on the node's reader goroutine. It must not send requests.
func (m *logiMgr) onEvent(ln *logiNode, msg []byte) {
	dev := msg[1]
	m.mu.Lock()
	ld := ln.devs[dev]
	m.mu.Unlock()
	if ld == nil && ln.n.Receiver {
		return
	}
	// receiver: device connected / disconnected
	if msg[0] == hidpp.ReportShort && msg[2] == 0x41 && len(msg) >= 5 {
		if ld != nil {
			m.mu.Lock()
			if msg[4]&0x40 == 0 {
				ld.probe = true
			} else if ld.online {
				ld.online = false
				ld.cache = nil
			}
			m.mu.Unlock()
			m.poke()
		}
		return
	}
	if ld == nil || msg[0] != hidpp.ReportLong || len(msg) < 12 || msg[3]&0x0F != 0 {
		return
	}
	m.mu.Lock()
	reprog, wds, online, name := ld.reprog, ld.wds, ld.online, ld.name
	m.mu.Unlock()
	switch {
	case wds != 0 && msg[2] == wds:
		// the device reconnected (e.g. woke up): it lost its settings
		m.mu.Lock()
		ld.probe = true
		m.mu.Unlock()
		m.poke()
	case !online:
		m.mu.Lock()
		ld.probe = true
		m.mu.Unlock()
		m.poke()
	case reprog != 0 && msg[2] == reprog && msg[3]>>4 == 0:
		var now []uint16
		for i := 4; i+1 < 12; i += 2 {
			if c := binary.BigEndian.Uint16(msg[i:]); c != 0 {
				now = append(now, c)
			}
		}
		m.buttons(ld, name, ln.n.BusID, now)
	case reprog != 0 && msg[2] == reprog && msg[3]>>4 == 1:
		m.mu.Lock()
		if ld.gesture {
			ld.gx += int(int16(binary.BigEndian.Uint16(msg[4:])))
			ld.gy += int(int16(binary.BigEndian.Uint16(msg[6:])))
		}
		m.mu.Unlock()
	}
}

// GestureDir names a gesture from the movement while the button was held.
func GestureDir(dx, dy int) string {
	const min = 50
	ax, ay := dx, dy
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	switch {
	case ax < min && ay < min:
		return "gesture_tap"
	case ay >= ax && dy < 0:
		return "gesture_up"
	case ay >= ax:
		return "gesture_down"
	case dx < 0:
		return "gesture_left"
	default:
		return "gesture_right"
	}
}

func (m *logiMgr) buttons(ld *logiDev, name, busid string, now []uint16) {
	c := m.cfgFor(name)
	cur := map[uint16]bool{}
	for _, cid := range now {
		cur[cid] = true
	}
	m.mu.Lock()
	held := ld.held
	ld.held = cur
	var presses, releases []uint16
	for cid := range cur {
		if !held[cid] {
			presses = append(presses, cid)
		}
	}
	for cid := range held {
		if !cur[cid] {
			releases = append(releases, cid)
		}
	}
	m.mu.Unlock()
	gest := hasGestures(c)
	for _, cid := range releases {
		if cid == cidGesture && gest {
			m.mu.Lock()
			dir := GestureDir(ld.gx, ld.gy)
			ld.gesture = false
			m.mu.Unlock()
			if a := c.Buttons[dir]; a.Type != "" {
				m.h.logiAction(busid, a, true)
				m.h.logiAction(busid, a, false)
			}
			continue
		}
		m.mu.Lock()
		a, ok := ld.downActs[cid]
		delete(ld.downActs, cid)
		m.mu.Unlock()
		if ok {
			m.h.logiAction(busid, a, false)
		}
	}
	for _, cid := range presses {
		if cid == cidGesture && gest {
			m.mu.Lock()
			ld.gesture, ld.gx, ld.gy = true, 0, 0
			m.mu.Unlock()
			continue
		}
		if a := c.Buttons[cidKey(cid)]; a.Type != "" {
			m.mu.Lock()
			ld.downActs[cid] = a
			m.mu.Unlock()
			m.h.logiAction(busid, a, true)
		}
	}
}

// logiAction sends a remapped button's action to the computer that owns the
// receiver (busid).
func (h *Hub) logiAction(busid string, a LogiAction, down bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.devices[busid]
	if d == nil {
		return
	}
	h.touched()
	c := h.clients[d.Owner]
	v := int32(0)
	if down {
		v = 1
	}
	switch a.Type {
	case "button":
		if a.Button >= 0x110 && a.Button < 0x120 {
			h.handleButton(d, rawEvent{Type: evKey, Code: a.Button, Value: v})
		}
	case "keys":
		if c == nil {
			return
		}
		ks := a.Keys
		if down {
			for _, k := range ks {
				c.send(proto.KeyFrame(proto.MsgKey, k, 1))
				d.sentKeys[k] = true
			}
		} else {
			for i := len(ks) - 1; i >= 0; i-- {
				if d.sentKeys[ks[i]] {
					delete(d.sentKeys, ks[i])
					c.send(proto.KeyFrame(proto.MsgKey, ks[i], 0))
				}
			}
		}
	case "switch":
		if down && a.Target != "" {
			h.runHotkey(&Hotkey{Target: a.Target}, d)
		}
	}
}

// ---- web API ----

type LogiInfo struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	Firmware    string            `json:"firmware"`
	Online      bool              `json:"online"`
	Receiver    string            `json:"receiver"`
	Battery     *hidpp.Battery    `json:"battery,omitempty"`
	DPI         *hidpp.DPIInfo    `json:"dpi,omitempty"`
	SmartShift  *hidpp.SmartShift `json:"smartshift,omitempty"`
	WheelInvert *bool             `json:"wheel_invert,omitempty"`
	ThumbInvert *bool             `json:"thumb_invert,omitempty"`
	Backlight   *hidpp.Backlight  `json:"backlight,omitempty"`
	FnSwap      *bool             `json:"fn_swap,omitempty"`
	Controls    []hidpp.Control   `json:"controls,omitempty"`
	Gestures    bool              `json:"gestures"`
	Dark        bool              `json:"dark"` // backlight off: the computer sleeps
	Settings    *LogiCfg          `json:"settings"`
	Error       string            `json:"error,omitempty"`
}

type LogiList struct {
	Devices []*LogiInfo `json:"devices"`
	Asleep  int         `json:"asleep"` // paired devices that are not connected now
}

func (m *logiMgr) id(ld *logiDev) string {
	return fmt.Sprintf("%s/%d", filepath.Base(ld.node.n.Path), ld.idx)
}

func (m *logiMgr) find(id string) *logiDev {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ln := range m.nodes {
		for _, ld := range ln.devs {
			if ld.name != "" && m.id(ld) == id {
				return ld
			}
		}
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

func (m *logiMgr) info(ld *logiDev, fresh bool) *LogiInfo {
	m.mu.Lock()
	if ld.cache != nil && !fresh && time.Since(ld.cacheTime) < 30*time.Second {
		c := *ld.cache
		m.mu.Unlock()
		c.Settings = m.cfgFor(c.Name)
		return &c
	}
	inf := &LogiInfo{ID: m.id(ld), Name: ld.name, Kind: ld.kind, Firmware: ld.fw, Online: ld.online,
		Receiver: ld.node.n.BusID, Dark: ld.dark}
	for _, ct := range ld.controls {
		if ct.Divertable {
			inf.Controls = append(inf.Controls, ct)
			if ct.CID == cidGesture && ct.RawXY {
				inf.Gestures = true
			}
		}
	}
	m.mu.Unlock()
	inf.Settings = m.cfgFor(ld.name)
	if !inf.Online {
		return inf
	}
	d := ld.d
	b, err := d.Battery()
	if err == hidpp.ErrTimeout || hidpp.Asleep(err) {
		m.setOnline(ld, false)
		inf.Online = false
		return inf
	}
	inf.Battery = b
	inf.DPI, _ = d.DPI()
	inf.SmartShift, _ = d.SmartShift()
	if v, err := d.WheelInvert(); err == nil {
		inf.WheelInvert = ptr(v)
	}
	if v, err := d.ThumbInvert(); err == nil {
		inf.ThumbInvert = ptr(v)
	}
	inf.Backlight, _ = d.Backlight()
	if v, err := d.FnSwap(); err == nil {
		inf.FnSwap = ptr(v)
	}
	m.mu.Lock()
	ld.cache, ld.cacheTime = inf, time.Now()
	m.mu.Unlock()
	cp := *inf
	return &cp
}

func (m *logiMgr) List(fresh bool) LogiList {
	m.mu.Lock()
	var devs []*logiDev
	asleep := 0
	for _, ln := range m.nodes {
		for i, ld := range ln.devs {
			if ld.name != "" {
				devs = append(devs, ld)
			} else if ln.asleep[i] {
				asleep++
			}
		}
	}
	m.mu.Unlock()
	out := LogiList{Devices: []*LogiInfo{}, Asleep: asleep}
	for _, ld := range devs {
		out.Devices = append(out.Devices, m.info(ld, fresh))
	}
	sort.Slice(out.Devices, func(i, j int) bool { return out.Devices[i].Name < out.Devices[j].Name })
	return out
}

// Save stores new settings for a device and applies them now if it is online.
func (m *logiMgr) Save(id string, c *LogiCfg) (*LogiInfo, error) {
	ld := m.find(id)
	if ld == nil {
		return nil, fmt.Errorf("unknown device")
	}
	if c.Buttons != nil {
		for k, a := range c.Buttons {
			if a.Type == "" {
				delete(c.Buttons, k)
			}
		}
	}
	m.h.mu.Lock()
	if m.h.cfg.Logitech == nil {
		m.h.cfg.Logitech = map[string]*LogiCfg{}
	}
	m.h.cfg.Logitech[ld.name] = c
	m.h.markSave()
	m.h.mu.Unlock()
	m.mu.Lock()
	online := ld.online
	m.mu.Unlock()
	var err error
	if online {
		err = m.apply(ld)
	}
	inf := m.info(ld, true)
	if err != nil {
		inf.Error = err.Error()
	}
	return inf, nil
}
