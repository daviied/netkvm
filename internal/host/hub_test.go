//go:build linux

package host

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

func startHub(t *testing.T) (*Hub, string) {
	dir := t.TempDir()
	cfg, err := LoadConfig(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cert, _, err := LoadOrCreateCert(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHub(cfg, filepath.Join(dir, "config.json"))
	go h.broadcastLoop()
	go h.saveLoop()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	go h.ServeClients(addr, cert)
	time.Sleep(100 * time.Millisecond)
	return h, addr
}

type testClient struct {
	t    *testing.T
	conn *tls.Conn
}

func dial(t *testing.T, addr, name, pw string) (*testClient, proto.Welcome) {
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := proto.JSONFrame(proto.MsgHello, proto.Hello{Proto: proto.ProtoVersion, Name: name, Password: pw})
	c.Write(f)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	typ, p, err := proto.ReadFrame(c, nil)
	if err != nil || typ != proto.MsgWelcome {
		t.Fatalf("welcome: %v %d", err, typ)
	}
	var w proto.Welcome
	json.Unmarshal(p, &w)
	return &testClient{t, c}, w
}

// next returns the next non-state, non-ping frame.
func (c *testClient) next() (byte, []byte) {
	for {
		c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		typ, p, err := proto.ReadFrame(c.conn, nil)
		if err != nil {
			c.t.Fatalf("read: %v", err)
		}
		if typ != proto.MsgState && typ != proto.MsgPing {
			return typ, p
		}
	}
}

func TestWrongPassword(t *testing.T) {
	_, addr := startHub(t)
	_, w := dial(t, addr, "a", "nope")
	if w.OK {
		t.Fatal("expected rejection")
	}
}

func TestForwardAndHotkey(t *testing.T) {
	h, addr := startHub(t)
	a, w := dial(t, addr, "alpha", "password")
	if !w.OK {
		t.Fatal(w.Error)
	}
	b, _ := dial(t, addr, "bravo", "password")
	time.Sleep(100 * time.Millisecond)

	d := &Device{ID: "1-1", Key: "k", Name: "kbd", Mode: "input", Owner: "alpha", Follow: true,
		readers: map[string]*nodeReader{}, sentKeys: map[uint16]bool{}, sentBtns: map[uint16]bool{}}
	h.mu.Lock()
	h.devices[d.ID] = d
	h.mu.Unlock()
	r := &nodeReader{}

	// Key A down/up and a mouse move go to alpha.
	h.handleInput(d, r, []rawEvent{{evKey, 30, 1}, {evSyn, 0, 0}})
	if typ, p := a.next(); typ != proto.MsgKey || proto.U16(p) != 30 || p[2] != 1 {
		t.Fatalf("got %d %v", typ, p)
	}
	h.handleInput(d, r, []rawEvent{{evKey, 30, 0}, {evRel, relX, 5}, {evRel, relY, -3}, {evSyn, 0, 0}})
	if typ, p := a.next(); typ != proto.MsgKey || p[2] != 0 {
		t.Fatalf("got %d %v", typ, p)
	}
	if typ, p := a.next(); typ != proto.MsgMove || proto.I16(p) != 5 || proto.I16(p[2:]) != -3 {
		t.Fatalf("got %d %v", typ, p)
	}

	// Ctrl down goes to alpha; Ctrl+Alt+Right switches to bravo (next).
	h.handleInput(d, r, []rawEvent{{evKey, 29, 1}, {evSyn, 0, 0}})
	a.next() // ctrl down
	h.handleInput(d, r, []rawEvent{{evKey, 56, 1}, {evSyn, 0, 0}})
	a.next() // alt down
	h.handleInput(d, r, []rawEvent{{evKey, 106, 1}, {evSyn, 0, 0}})
	// alpha must get ctrl+alt released
	got := map[uint16]bool{}
	for i := 0; i < 2; i++ {
		typ, p := a.next()
		if typ != proto.MsgKey || p[2] != 0 {
			t.Fatalf("expected release, got %d %v", typ, p)
		}
		got[proto.U16(p)] = true
	}
	if !got[29] || !got[56] {
		t.Fatalf("releases %v", got)
	}
	h.mu.Lock()
	owner := d.Owner
	h.mu.Unlock()
	if owner != "bravo" {
		t.Fatalf("owner %q", owner)
	}
	// Releasing keys must not leak key-ups to bravo; next key goes to bravo.
	h.handleInput(d, r, []rawEvent{{evKey, 106, 0}, {evKey, 56, 0}, {evKey, 29, 0}, {evSyn, 0, 0}})
	h.handleInput(d, r, []rawEvent{{evKey, 48, 1}, {evSyn, 0, 0}})
	if typ, p := b.next(); typ != proto.MsgKey || proto.U16(p) != 48 || p[2] != 1 {
		t.Fatalf("bravo got %d %v", typ, p)
	}
}

func TestWiFiMotionOverUDP(t *testing.T) {
	h, addr := startHub(t)
	go h.ServeUDP(addr)
	time.Sleep(50 * time.Millisecond)
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := proto.JSONFrame(proto.MsgHello, proto.Hello{Proto: proto.ProtoVersion, Name: "wifi", Password: "password", WiFi: true})
	c.Write(f)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, p, err := proto.ReadFrame(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	var w proto.Welcome
	json.Unmarshal(p, &w)
	if len(w.UDPKey) != 32 {
		t.Fatalf("no udp key: %+v", w)
	}
	aead, _ := proto.NewAEAD(w.UDPKey)
	ua, _ := net.ResolveUDPAddr("udp", addr)
	uc, _ := net.DialUDP("udp", nil, ua)
	uc.Write(proto.SealPing(aead, w.UDPSession, 1))
	time.Sleep(100 * time.Millisecond)

	d := &Device{ID: "1-2", Key: "m", Name: "mouse", Mode: "input", Owner: "wifi", Follow: true,
		readers: map[string]*nodeReader{}, sentKeys: map[uint16]bool{}, sentBtns: map[uint16]bool{}}
	h.mu.Lock()
	h.devices[d.ID] = d
	h.mu.Unlock()
	r := &nodeReader{}
	h.handleInput(d, r, []rawEvent{{evRel, relX, 10}, {evSyn, 0, 0}})
	h.handleInput(d, r, []rawEvent{{evRel, relY, -4}, {evSyn, 0, 0}})

	uc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1500)
	var last proto.Motion
	for last.X != 10 || last.Y != -4 {
		n, err := uc.Read(buf)
		if err != nil {
			t.Fatalf("udp read: %v (last %+v)", err, last)
		}
		_, m, err := proto.OpenMotion(aead, buf[:n])
		if err != nil {
			t.Fatal(err)
		}
		last = m
	}
	// A click must be preceded by a TCP sync carrying the motion totals.
	h.handleInput(d, r, []rawEvent{{evKey, 0x110, 1}, {evSyn, 0, 0}})
	tc := &testClient{t, c}
	typ, p := tc.next()
	if typ != proto.MsgMotionSync {
		t.Fatalf("expected sync, got %d", typ)
	}
	if _, m, _ := proto.ParseSync(p); m.X != 10 || m.Y != -4 {
		t.Fatalf("sync %+v", m)
	}
	if typ, _ := tc.next(); typ != proto.MsgButton {
		t.Fatalf("expected button, got %d", typ)
	}
}

func TestGestureDir(t *testing.T) {
	cases := map[[2]int]string{{0, 0}: "gesture_tap", {10, -20}: "gesture_tap", {5, -200}: "gesture_up",
		{30, 150}: "gesture_down", {-120, 40}: "gesture_left", {300, -10}: "gesture_right"}
	for in, want := range cases {
		if got := GestureDir(in[0], in[1]); got != want {
			t.Errorf("GestureDir%v = %s, want %s", in, got, want)
		}
	}
}

func TestMagicPacket(t *testing.T) {
	p, err := magicPacket("aa:bb:cc:dd:ee:ff")
	if err != nil || len(p) != 102 || p[0] != 0xFF || p[6] != 0xAA || p[101] != 0xFF || p[96] != 0xAA {
		t.Fatalf("% x %v", p, err)
	}
	if _, err := magicPacket("nope"); err == nil {
		t.Fatal("bad MAC accepted")
	}
}

func TestOwnerDark(t *testing.T) {
	h := NewHub(defaultConfig(), "")
	h.devices["1-1"] = &Device{ID: "1-1", Owner: "pc"}
	h.started = time.Now()
	if h.ownerDark("1-1") {
		t.Fatal("dark during startup grace")
	}
	h.started = time.Now().Add(-time.Minute)
	if !h.ownerDark("1-1") {
		t.Fatal("offline owner should be dark")
	}
	h.clients["pc"] = &clientConn{name: "pc", power: powerActive}
	if h.ownerDark("1-1") {
		t.Fatal("active owner dark")
	}
	h.clients["pc"].power = powerScreenOff
	if !h.ownerDark("1-1") {
		t.Fatal("screen-off owner not dark")
	}
	h.devices["1-1"].Owner = ""
	if h.ownerDark("1-1") {
		t.Fatal("no owner should stay lit")
	}
}

func TestIdleFor(t *testing.T) {
	h := NewHub(defaultConfig(), "")
	h.started = time.Now().Add(-time.Hour)
	if h.idleFor() < 59*time.Minute {
		t.Fatal("idle should count from start")
	}
	h.mu.Lock()
	h.touched()
	h.mu.Unlock()
	if h.idleFor() > time.Second {
		t.Fatal("touch did not reset idle")
	}
}

func TestPortPath(t *testing.T) {
	cases := map[string]string{
		"9-8.3.2": "/sys/bus/usb/devices/9-8.3/9-8.3:1.0/9-8.3-port2",
		"9-4":     "/sys/bus/usb/devices/usb9/9-0:1.0/usb9-port4",
		"1-2.10":  "/sys/bus/usb/devices/1-2/1-2:1.0/1-2-port10",
	}
	for in, want := range cases {
		if got, err := portPath(in); err != nil || got != want {
			t.Errorf("portPath(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := portPath("usb9"); err == nil {
		t.Error("bad id accepted")
	}
}
