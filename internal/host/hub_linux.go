//go:build linux

package host

import (
	"log"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daviied/netkvm/internal/keys"
	"github.com/daviied/netkvm/internal/proto"
	"github.com/daviied/netkvm/internal/update"
)

func logf(f string, a ...any) { log.Printf(f, a...) }

type Device struct {
	ID       string // busid
	Key      string // stable config key
	Name     string
	Mode     string // effective: input, usb, ignore, pending
	CfgMode  string
	Owner    string
	Follow   bool
	VID, PID string
	seen     int

	// input mode
	readers  map[string]*nodeReader
	sentKeys map[uint16]bool
	sentBtns map[uint16]bool
	kbd      bool // has a keyboard input node

	// usb mode
	bound      bool // bound to usbip-host now
	importing  bool // a client import is binding it
	unbinding  bool
	bindErr    string
	attachedTo string // client name
	attachedIP string
}

type Hub struct {
	mu          sync.Mutex
	cfg         *Config
	cfgPath     string
	DataDir     string
	clients     map[string]*clientConn
	devices     map[string]*Device
	pressed     map[uint16]bool
	swallowed   map[uint16]bool
	dirty       chan struct{}
	saveCh      chan struct{}
	udp         *net.UDPConn
	udpSessions map[uint64]*clientConn
	upd         *update.Checker
	logi        *logiMgr
	started     time.Time
	offline     map[string]time.Time // client name -> when it disconnected
	wolSent     map[string]time.Time
	lastInput   time.Time       // any keyboard/mouse input (backlight idle timer)
	cycling     map[string]bool // bus ids being power cycled
	gdb         map[string]*gdbServer
	usbDark     map[string]bool // plain USB keyboards put in USB suspend
	usbIdle     map[string]bool // ... only because of idleness
	usbIdleAny  atomic.Bool
	Version     string
	Fingerprint string
}

func NewHub(cfg *Config, cfgPath string) *Hub {
	return &Hub{
		cfg:         cfg,
		cfgPath:     cfgPath,
		clients:     map[string]*clientConn{},
		devices:     map[string]*Device{},
		pressed:     map[uint16]bool{},
		swallowed:   map[uint16]bool{},
		udpSessions: map[uint64]*clientConn{},
		started:     time.Now(),
		offline:     map[string]time.Time{},
		wolSent:     map[string]time.Time{},
		usbDark:     map[string]bool{},
		cycling:     map[string]bool{},
		gdb:         map[string]*gdbServer{},
		usbIdle:     map[string]bool{},
		dirty:       make(chan struct{}, 1),
		saveCh:      make(chan struct{}, 1),
	}
}

func (h *Hub) Run() {
	go h.broadcastLoop()
	go h.saveLoop()
	loadStubModule()
	for {
		h.scan()
		time.Sleep(1500 * time.Millisecond)
	}
}

func (h *Hub) markDirty() {
	select {
	case h.dirty <- struct{}{}:
	default:
	}
}

func (h *Hub) markSave() {
	select {
	case h.saveCh <- struct{}{}:
	default:
	}
}

func (h *Hub) saveLoop() {
	for range h.saveCh {
		time.Sleep(300 * time.Millisecond)
		h.mu.Lock()
		err := SaveConfig(h.cfgPath, h.cfg)
		h.mu.Unlock()
		if err != nil {
			logf("save config: %v", err)
		}
	}
}

func (h *Hub) broadcastLoop() {
	for range h.dirty {
		time.Sleep(30 * time.Millisecond)
		h.mu.Lock()
		for _, c := range h.clients {
			if f, err := proto.JSONFrame(proto.MsgState, h.stateFor(c.name)); err == nil {
				c.send(f)
			}
		}
		h.mu.Unlock()
	}
}

func (h *Hub) devCfg(key string) *DeviceCfg {
	dc := h.cfg.Devices[key]
	if dc == nil {
		dc = &DeviceCfg{Mode: "auto", Follow: true}
		h.cfg.Devices[key] = dc
		h.markSave()
	}
	return dc
}

// scan syncs devices with sysfs.
func (h *Hub) scan() {
	found := scanUSB()
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := false
	for id, d := range h.devices {
		if u, ok := found[id]; !ok || u.StableKey() != d.Key {
			h.removeDevice(d)
			changed = true
		}
	}
	for id, u := range found {
		if u.Class == "09" { // hubs
			continue
		}
		d := h.devices[id]
		if d == nil {
			dc := h.devCfg(u.StableKey())
			d = &Device{
				ID: id, Key: u.StableKey(), Name: u.DisplayName(), VID: u.VID, PID: u.PID,
				Mode: "pending", CfgMode: dc.Mode, Owner: dc.Owner, Follow: dc.Follow,
				readers: map[string]*nodeReader{}, sentKeys: map[uint16]bool{}, sentBtns: map[uint16]bool{},
			}
			if dc.Name != "" {
				d.Name = dc.Name
			}
			h.devices[id] = d
			changed = true
		}
		d.seen++
		want := d.CfgMode
		if want == "auto" || want == "" {
			switch {
			case u.hasInput() || u.HIDBoot:
				want = "input"
			case u.Driver == "usbip-host":
				want = "usb" // already exported (e.g. after restart)
			case d.seen < 3:
				want = "pending" // wait for evdev nodes to appear
			default:
				want = "usb"
			}
		}
		if want != d.Mode {
			h.applyMode(d, want)
			changed = true
		}
		if d.Mode != "usb" && u.Driver == "usbip-host" && !d.unbinding {
			d.unbinding = true
			go func(d *Device, id string) {
				usbipUnbind(id)
				h.mu.Lock()
				d.unbinding = false
				h.mu.Unlock()
			}(d, id)
		}
		d.kbd = false
		for _, n := range u.Nodes {
			d.kbd = d.kbd || n.IsKbd
		}
		switch d.Mode {
		case "input":
			for _, n := range u.Nodes {
				if (n.HasKey || n.HasRel) && d.readers[n.Event] == nil {
					h.startReader(d, n)
				}
			}
		case "usb":
			// The device stays on its normal driver until a client imports
			// it. Some devices (e.g. the HP Prime) reset when nobody polls
			// them, so binding early makes them drop off the bus.
			st := usbipStatus(id)
			d.bound = u.Driver == "usbip-host"
			if d.attachedTo != "" && st != usbipUsed && !d.importing {
				d.attachedTo, d.attachedIP = "", ""
				changed = true
			}
			if d.bound && st != usbipUsed && !d.importing && !d.unbinding && d.attachedTo == "" {
				d.unbinding = true
				go func(d *Device, id string) {
					usbipUnbind(id)
					h.mu.Lock()
					d.unbinding = false
					h.mu.Unlock()
				}(d, id)
			}
		}
	}
	h.syncGDB()
	if changed {
		h.markDirty()
	}
}

func (h *Hub) applyMode(d *Device, mode string) {
	logf("device %s (%s): mode %s -> %s", d.ID, d.Name, d.Mode, mode)
	// leave old mode
	if d.Mode == "input" {
		h.releaseSent(d)
		for k, r := range d.readers {
			r.Close()
			delete(d.readers, k)
		}
	}
	if d.Mode == "usb" && mode != "usb" {
		d.bound, d.attachedTo, d.attachedIP, d.bindErr = false, "", "", ""
	}
	d.Mode = mode
	if mode == "usb" {
		d.bindErr = ""
	}
}

func (h *Hub) removeDevice(d *Device) {
	logf("device %s (%s) removed", d.ID, d.Name)
	h.releaseSent(d)
	for _, r := range d.readers {
		r.Close()
	}
	delete(h.devices, d.ID)
}

func (h *Hub) startReader(d *Device, n inputNode) {
	r, err := openNode(n.Event, n.HiRes)
	if err != nil {
		logf("open %s: %v", n.Event, err)
		return
	}
	logf("grabbed %s (%s) for %s", n.Event, n.Name, d.Name)
	d.readers[n.Event] = r
	go func() {
		err := r.run(func(r *nodeReader, evs []rawEvent) { h.handleInput(d, r, evs) })
		logf("%s closed: %v", n.Event, err)
		h.mu.Lock()
		if d.readers[n.Event] == r {
			delete(d.readers, n.Event)
		}
		h.mu.Unlock()
		r.Close()
	}()
}

// ---- input forwarding ----

func (h *Hub) handleInput(d *Device, r *nodeReader, evs []rawEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.devices[d.ID] != d || d.Mode != "input" {
		return
	}
	h.touched()
	for _, ev := range evs {
		switch ev.Type {
		case evKey:
			if ev.Code >= 0x100 && ev.Code < 0x200 {
				h.handleButton(d, ev)
			} else {
				h.handleKey(d, ev)
			}
		case evRel:
			switch ev.Code {
			case relX:
				r.dx += ev.Value
			case relY:
				r.dy += ev.Value
			case relWheel:
				if !r.hiRes {
					r.wv += ev.Value * 120
				}
			case relHWheel:
				if !r.hiRes {
					r.wh += ev.Value * 120
				}
			case relWheelHR:
				r.wv += ev.Value
			case relHWheelHR:
				r.wh += ev.Value
			}
		case evSyn:
			if ev.Code != 0 {
				continue
			}
			if c := h.clients[d.Owner]; c != nil && (r.dx != 0 || r.dy != 0 || r.wv != 0 || r.wh != 0) {
				h.sendMotion(c, r.dx, r.dy, r.wv, r.wh)
			}
			r.dx, r.dy, r.wv, r.wh = 0, 0, 0, 0
		}
	}
}

func clamp16(v int32) int16 {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(v)
}

func (h *Hub) handleKey(d *Device, ev rawEvent) {
	code := ev.Code
	switch ev.Value {
	case 1:
		h.pressed[code] = true
		if hk := h.matchHotkey(code); hk != nil {
			h.swallowed[code] = true
			h.runHotkey(hk, d)
			return
		}
	case 0:
		delete(h.pressed, code)
		if h.swallowed[code] {
			delete(h.swallowed, code)
			return
		}
	case 2:
		if h.swallowed[code] {
			return
		}
	}
	c := h.clients[d.Owner]
	switch ev.Value {
	case 1:
		h.maybeWake(d.Owner)
		if c != nil {
			c.send(proto.KeyFrame(proto.MsgKey, code, 1))
			d.sentKeys[code] = true
		}
	case 0:
		if d.sentKeys[code] {
			delete(d.sentKeys, code)
			if c != nil {
				c.send(proto.KeyFrame(proto.MsgKey, code, 0))
			}
		}
	case 2:
		if d.sentKeys[code] && c != nil {
			c.send(proto.KeyFrame(proto.MsgKey, code, 2))
		}
	}
}

func (h *Hub) handleButton(d *Device, ev rawEvent) {
	c := h.clients[d.Owner]
	if c != nil {
		c.syncMotion()
	}
	if ev.Value == 1 {
		h.maybeWake(d.Owner)
		if c != nil {
			c.send(proto.KeyFrame(proto.MsgButton, ev.Code, 1))
			d.sentBtns[ev.Code] = true
		}
	} else if ev.Value == 0 && d.sentBtns[ev.Code] {
		delete(d.sentBtns, ev.Code)
		if c != nil {
			c.send(proto.KeyFrame(proto.MsgButton, ev.Code, 0))
		}
	}
}

// releaseSent sends key/button ups for everything the current owner holds.
func (h *Hub) releaseSent(d *Device) {
	c := h.clients[d.Owner]
	for k := range d.sentKeys {
		if c != nil {
			c.send(proto.KeyFrame(proto.MsgKey, k, 0))
		}
		delete(d.sentKeys, k)
	}
	for k := range d.sentBtns {
		if c != nil {
			c.send(proto.KeyFrame(proto.MsgButton, k, 0))
		}
		delete(d.sentBtns, k)
	}
}

func (h *Hub) matchHotkey(code uint16) *Hotkey {
	held := map[uint16]bool{}
	for k := range h.pressed {
		held[keys.Canonical(k)] = true
	}
	cc := keys.Canonical(code)
	for i := range h.cfg.Hotkeys {
		hk := &h.cfg.Hotkeys[i]
		if len(hk.Keys) == 0 || len(hk.Keys) != len(held) {
			continue
		}
		hasCode, all := false, true
		for _, k := range hk.Keys {
			k = keys.Canonical(k)
			if k == cc {
				hasCode = true
			}
			if !held[k] {
				all = false
			}
		}
		if hasCode && all {
			return hk
		}
	}
	return nil
}

func (h *Hub) onlineNames() []string {
	var n []string
	for name := range h.clients {
		n = append(n, name)
	}
	sort.Strings(n)
	return n
}

func (h *Hub) runHotkey(hk *Hotkey, from *Device) {
	target := hk.Target
	switch target {
	case TargetNone:
		target = ""
	case TargetNext, TargetPrev:
		names := h.onlineNames()
		if len(names) == 0 {
			return
		}
		idx := -1
		for i, n := range names {
			if n == from.Owner {
				idx = i
			}
		}
		if target == TargetNext {
			idx = (idx + 1) % len(names)
		} else {
			if idx <= 0 {
				idx = len(names)
			}
			idx--
		}
		target = names[idx]
	}
	logf("hotkey: switching to %q", target)
	h.switchAll(target)
}

// switchAll moves every "follow" device to target.
func (h *Hub) switchAll(target string) {
	for _, d := range h.devices {
		if d.Follow {
			h.setOwner(d, target)
		}
	}
}

func (h *Hub) setOwner(d *Device, owner string) {
	if d.Owner == owner {
		return
	}
	h.releaseSent(d)
	if d.Mode == "usb" && d.attachedTo != "" && d.attachedTo != owner {
		id := d.ID
		d.attachedTo, d.attachedIP = "", ""
		go func() { usbipKick(id); h.markDirty() }()
	}
	d.Owner = owner
	h.devCfg(d.Key).Owner = owner
	h.markSave()
	h.markDirty()
	h.powerChanged()
}

// ---- USB/IP access control ----

func (h *Hub) usbOwnedByIP(ip string, _ bool) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []string
	for _, d := range h.devices {
		if d.Mode != "usb" {
			continue
		}
		if c := h.clients[d.Owner]; c != nil && c.ip == ip {
			ids = append(ids, d.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func (h *Hub) markAttached(busid, ip string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d := h.devices[busid]; d != nil {
		d.attachedTo, d.attachedIP = d.Owner, ip
	}
	h.markDirty()
}

// ---- state ----

func (h *Hub) stateFor(you string) proto.State {
	st := proto.State{You: you}
	ids := make([]string, 0, len(h.devices))
	for id := range h.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		d := h.devices[id]
		if d.Mode != "input" && d.Mode != "usb" && d.Mode != "gdb" {
			continue
		}
		st.Devices = append(st.Devices, proto.Device{
			ID: d.ID, Name: d.Name, Kind: d.Mode, Owner: d.Owner, AttachedTo: d.attachedTo,
			Follow: d.Follow, VID: d.VID, PID: d.PID, Keyboard: d.kbd,
		})
		if gi := h.gdbInfo(d); gi != nil {
			dv := &st.Devices[len(st.Devices)-1]
			dv.GDBPort, dv.SerialPort, dv.Status = gi.GDBPort, gi.SerialPort, gi.Status
		}
	}
	for _, n := range h.allClientNames() {
		c := proto.Client{Name: n}
		if cc := h.clients[n]; cc != nil {
			c.Online, c.OS, c.Addr, c.USB, c.Power = true, cc.os, cc.ip, cc.usb, cc.power
		}
		if cfg := h.cfg.Clients[n]; cfg != nil {
			c.MAC, c.WoL = cfg.MAC, cfg.WoL
		}
		st.Clients = append(st.Clients, c)
	}
	return st
}

func (h *Hub) allClientNames() []string {
	set := map[string]bool{}
	for _, n := range h.cfg.KnownClients {
		set[n] = true
	}
	for n := range h.clients {
		set[n] = true
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// handleRequest processes a client request (take/release).
func (h *Hub) handleRequest(from string, r proto.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch r.Action {
	case "take", "release":
		d := h.devices[r.Device]
		if d == nil {
			return
		}
		if r.Action == "take" {
			h.setOwner(d, from)
		} else if d.Owner == from {
			h.setOwner(d, "")
		}
	case "power":
		c := h.clients[from]
		if c == nil || (r.Power != powerActive && r.Power != powerScreenOff && r.Power != powerSleep) {
			return
		}
		if c.power != r.Power {
			logf("client %s: power %s", from, r.Power)
			c.power = r.Power
			h.markDirty()
			h.powerChanged()
		}
	case "take_all":
		h.switchAll(from)
	case "release_all":
		for _, d := range h.devices {
			if d.Owner == from {
				h.setOwner(d, "")
			}
		}
	}
}
