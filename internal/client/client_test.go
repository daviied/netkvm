package client

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

type fakeRaw struct {
	mu  sync.Mutex
	log []string
}

func (f *fakeRaw) add(s string)            { f.mu.Lock(); f.log = append(f.log, s); f.mu.Unlock() }
func (f *fakeRaw) Key(c uint16, v int)     { f.add(fmt.Sprintf("key %d %d", c, v)) }
func (f *fakeRaw) Move(x, y int32)         { f.add(fmt.Sprintf("move %d %d", x, y)) }
func (f *fakeRaw) Button(c uint16, d bool) { f.add(fmt.Sprintf("btn %d %v", c, d)) }
func (f *fakeRaw) Wheel(v, h int32)        { f.add(fmt.Sprintf("wheel %d %d", v, h)) }
func (f *fakeRaw) Close()                  {}
func (f *fakeRaw) get() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func selfSigned(t *testing.T) tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestSessionInjectsAndReleases(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cert := selfSigned(t)
	ln, _ := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	defer ln.Close()
	gotHello := make(chan proto.Hello, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, p, _ := proto.ReadFrame(c, nil)
		var h proto.Hello
		json.Unmarshal(p, &h)
		gotHello <- h
		w, _ := proto.JSONFrame(proto.MsgWelcome, proto.Welcome{OK: true, Name: h.Name})
		c.Write(w)
		c.Write(proto.KeyFrame(proto.MsgKey, 30, 1))
		c.Write(proto.KeyFrame(proto.MsgKey, 56, 1)) // Alt held
		c.Write(proto.KeyFrame(proto.MsgKey, 30, 0))
		c.Write(proto.PairFrame(proto.MsgMove, 3, -4))
		c.Write(proto.KeyFrame(proto.MsgButton, 0x110, 1))
		c.Write(proto.PairFrame(proto.MsgWheel, -120, 0))
		time.Sleep(200 * time.Millisecond) // then drop: client must release Alt + button
	}()

	raw := &fakeRaw{}
	cfg := &Config{Host: ln.Addr().String(), Password: "password", Name: "laptop", Sensitivity: 1}
	c := &Client{cfg: cfg, kick: make(chan struct{}, 1)}
	c.usb = newUSBManager(func() string { return "" })
	c.inj = &Injector{raw: raw, keys: map[uint16]bool{}, btns: map[uint16]bool{}, sens: 1, mappedKy: map[uint16]uint16{}}
	go c.Run()

	h := <-gotHello
	if h.Name != "laptop" || h.Password != "password" || h.Proto != proto.ProtoVersion {
		t.Fatalf("hello %+v", h)
	}
	time.Sleep(600 * time.Millisecond)
	want := []string{"key 30 1", "key 56 1", "key 30 0", "move 3 -4", "btn 272 true", "wheel -120 0", "key 56 0", "btn 272 false"}
	got := raw.get()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if c.Config().Fingerprint == "" {
		t.Fatal("fingerprint not pinned")
	}
}

func TestFingerprintMismatch(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ln, _ := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{selfSigned(t)}})
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	c := &Client{cfg: &Config{Host: ln.Addr().String(), Fingerprint: "AA:BB"}, kick: make(chan struct{}, 1)}
	c.usb = newUSBManager(func() string { return "" })
	err := c.session(*c.cfg)
	if err != errFingerprint || !c.fpMismatch {
		t.Fatalf("err=%v mismatch=%v", err, c.fpMismatch)
	}
}

func TestApplyMotionLossAndOrder(t *testing.T) {
	raw := &fakeRaw{}
	c := &Client{}
	c.inj = &Injector{raw: raw, keys: map[uint16]bool{}, btns: map[uint16]bool{}, sens: 1, mappedKy: map[uint16]uint16{}}
	c.applyMotion(1, proto.Motion{X: 5, Y: 1})
	// seq 2 lost; seq 3 carries totals, so nothing is lost
	c.applyMotion(3, proto.Motion{X: 12, Y: 3, WV: 120})
	c.applyMotion(2, proto.Motion{X: 8, Y: 2}) // late duplicate: ignored
	c.applyMotion(3, proto.Motion{X: 12, Y: 3, WV: 120})
	want := "[move 5 1 move 7 2 wheel 120 0]"
	if got := fmt.Sprint(raw.get()); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}
