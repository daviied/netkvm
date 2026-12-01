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
