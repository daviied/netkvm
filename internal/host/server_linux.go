//go:build linux

package host

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

type clientConn struct {
	name, os, ip string
	usb          bool
	power        string     // active, screen_off, sleep
	wifi         *wifiState // nil unless the client asked for Wi-Fi mode
	conn         net.Conn
	out          chan []byte
	closed       chan struct{}
}

// send queues a frame. Caller may hold hub lock. Never blocks.
func (c *clientConn) send(f []byte) {
	select {
	case c.out <- f:
	case <-c.closed:
	default:
		logf("client %s: send queue full, disconnecting", c.name)
		c.conn.Close()
	}
}

func (c *clientConn) writer() {
	w := bufio.NewWriterSize(c.conn, 16384)
	for {
		select {
		case f := <-c.out:
			w.Write(f)
			for more := true; more; {
				select {
				case f = <-c.out:
					w.Write(f)
				default:
					more = false
				}
			}
			c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := w.Flush(); err != nil {
				c.conn.Close()
				return
			}
		case <-c.closed:
			return
		}
	}
}

// LoadOrCreateCert returns the host TLS certificate and its SHA-256 fingerprint.
func LoadOrCreateCert(dir string) (tls.Certificate, string, error) {
	cp, kp := filepath.Join(dir, "host.crt"), filepath.Join(dir, "host.key")
	if _, err := os.Stat(cp); os.IsNotExist(err) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: "netkvm-host"},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().AddDate(30, 0, 0),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		kb, _ := x509.MarshalECPrivateKey(key)
		os.MkdirAll(dir, 0o700)
		os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
		os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	}
	cert, err := tls.LoadX509KeyPair(cp, kp)
	if err != nil {
		return cert, "", err
	}
	return cert, Fingerprint(cert.Certificate[0]), nil
}

// Fingerprint formats a SHA-256 fingerprint as AB:CD:...
func Fingerprint(der []byte) string {
	s := sha256.Sum256(der)
	h := strings.ToUpper(hex.EncodeToString(s[:]))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

func (h *Hub) ServeClients(addr string, cert tls.Certificate) error {
	ln, err := h.listenTCP(addr)
	if err != nil {
		return err
	}
	logf("client listener on %s", addr)
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		if tc, ok := c.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
			tc.SetKeepAlive(true)
		}
		go h.handleClient(tls.Server(c, cfg))
	}
}

func (h *Hub) handleClient(conn *tls.Conn) {
	defer conn.Close()
	ip := conn.RemoteAddr().(*net.TCPAddr).IP.String()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	t, p, err := proto.ReadFrame(conn, nil)
	if err != nil || t != proto.MsgHello {
		return
	}
	var hello proto.Hello
	if json.Unmarshal(p, &hello) != nil {
		return
	}
	reject := func(msg string) {
		f, _ := proto.JSONFrame(proto.MsgWelcome, proto.Welcome{Error: msg})
		conn.Write(f)
		logf("client %s (%s) rejected: %s", hello.Name, ip, msg)
	}
	h.mu.Lock()
	okPw := h.cfg.CheckPassword(hello.Password)
	h.mu.Unlock()
	if !okPw {
		time.Sleep(time.Second)
		reject("wrong password")
		return
	}
	if hello.Proto != proto.ProtoVersion {
		reject("protocol version mismatch; update host and client")
		return
	}
	name := strings.TrimSpace(hello.Name)
	if name == "" || len(name) > 64 || strings.HasPrefix(name, "@") {
		reject("invalid client name")
		return
	}
	conn.SetDeadline(time.Time{})
	c := &clientConn{name: name, os: hello.OS, ip: ip, usb: hello.USB, conn: conn, power: powerActive,
		out: make(chan []byte, 8192), closed: make(chan struct{})}
	if hello.Power == powerScreenOff || hello.Power == powerSleep {
		c.power = hello.Power
	}

	welcome := proto.Welcome{OK: true, Name: name}
	if hello.WiFi {
		w, key, err := newWiFiState()
		if err == nil {
			c.wifi = w
			welcome.UDPKey, welcome.UDPSession = key, w.session
		}
	}

	h.mu.Lock()
	if old := h.clients[name]; old != nil {
		old.conn.Close()
		close(old.closed)
		if old.wifi != nil {
			delete(h.udpSessions, old.wifi.session)
		}
	}
	h.clients[name] = c
	if c.wifi != nil {
		h.udpSessions[c.wifi.session] = c
	}
	known := false
	for _, n := range h.cfg.KnownClients {
		known = known || n == name
	}
	if !known {
		h.cfg.KnownClients = append(h.cfg.KnownClients, name)
		h.markSave()
	}
	if h.cfg.Clients == nil {
		h.cfg.Clients = map[string]*ClientCfg{}
	}
	cc := h.cfg.Clients[name]
	if cc == nil {
		cc = &ClientCfg{}
		h.cfg.Clients[name] = cc
	}
	if (hello.MAC != "" && cc.MAC != hello.MAC) || cc.LastIP != ip {
		if hello.MAC != "" {
			cc.MAC = hello.MAC
		}
		cc.LastIP = ip
		h.markSave()
	}
	delete(h.offline, name)
	h.powerChanged()
	wf, _ := proto.JSONFrame(proto.MsgWelcome, welcome)
	c.out <- wf
	sf, _ := proto.JSONFrame(proto.MsgState, h.stateFor(name))
	c.out <- sf
	h.markDirty()
	h.mu.Unlock()
	logf("client %s connected from %s (%s, wifi=%v)", name, ip, hello.OS, hello.WiFi)

	go c.writer()
	if c.wifi != nil {
		go h.udpSender(c)
	}
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				c.send(proto.Frame(proto.MsgPing, nil))
			case <-c.closed:
				return
			}
		}
	}()

	buf := make([]byte, 4096)
	for {
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		t, p, err := proto.ReadFrame(conn, buf)
		if err != nil {
			break
		}
		if t == proto.MsgRequest {
			var r proto.Request
			if json.Unmarshal(p, &r) == nil {
				h.handleRequest(name, r)
			}
		}
	}

	h.mu.Lock()
	if h.clients[name] == c {
		delete(h.clients, name)
		close(c.closed)
		if c.wifi != nil {
			delete(h.udpSessions, c.wifi.session)
		}
		for _, d := range h.devices {
			if d.Owner == name {
				clear(d.sentKeys)
				clear(d.sentBtns)
			}
		}
		h.offline[name] = time.Now()
		h.markDirty()
		h.powerChanged()
	}
	h.mu.Unlock()
	logf("client %s disconnected", name)
}
