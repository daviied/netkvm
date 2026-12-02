package client

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daviied/netkvm/internal/proto"
	"github.com/daviied/netkvm/internal/update"
)

func logf(f string, a ...any) { log.Printf(f, a...) }

var Version = "dev"

type Client struct {
	mu         sync.Mutex
	cfg        *Config
	inj        *Injector
	injErr     string
	usb        *usbManager
	conn       net.Conn
	wmu        sync.Mutex
	connected  bool
	status     string
	lastErr    string
	serverFP   string
	fpMismatch bool
	state      proto.State
	kick       chan struct{}
	OnChange   func()

	upd     *update.Checker
	motion  motionState
	link    string // "ethernet" or "wifi"
	udpLast time.Time
	power   powerTracker
}

func New(cfg *Config) *Client {
	c := &Client{cfg: cfg, kick: make(chan struct{}, 1), status: "starting"}
	c.usb = newUSBManager(func() string { c.mu.Lock(); defer c.mu.Unlock(); return c.cfg.USBIPPath })
	inj, err := NewInjector()
	if err != nil {
		c.injErr = err.Error()
		logf("input injection unavailable: %v", err)
	} else {
		inj.SetOptions(cfg.Sensitivity, cfg.SwapAltCmd)
		c.inj = inj
	}
	return c
}

func (c *Client) changed() {
	if c.OnChange != nil {
		go c.OnChange()
	}
}

func (c *Client) setStatus(connected bool, status, errMsg string) {
	c.mu.Lock()
	c.connected, c.status, c.lastErr = connected, status, errMsg
	c.mu.Unlock()
	c.changed()
}

// Reconnect drops the current connection so new settings take effect.
func (c *Client) Reconnect() {
	c.mu.Lock()
	if c.conn != nil {
		c.conn.Close()
	}
	c.mu.Unlock()
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func hostAddr(h string) string {
	h = strings.TrimSpace(h)
	if _, _, err := net.SplitHostPort(h); err == nil {
		return h
	}
	return net.JoinHostPort(strings.Trim(h, "[]"), strconv.Itoa(proto.DefaultPort))
}

func (c *Client) Run() {
	backoff := time.Second
	for {
		c.mu.Lock()
		cfg := *c.cfg
		c.mu.Unlock()
		if cfg.Host == "" {
			c.setStatus(false, "not configured", "")
			<-c.kick
			continue
		}
		err := c.session(cfg)
		if c.inj != nil {
			c.inj.ReleaseAll()
		}
		c.mu.Lock()
		c.conn = nil
		st := c.state
		c.mu.Unlock()
		c.usb.reconcile(st, "", false)
		msg := ""
		if err != nil {
			msg = err.Error()
			logf("connection: %v", err)
		}
		c.setStatus(false, "disconnected", msg)
		select {
		case <-c.kick:
			backoff = time.Second
		case <-time.After(backoff):
			if backoff < 5*time.Second {
				backoff += time.Second
			}
		}
	}
}

var errFingerprint = errors.New("host TLS fingerprint changed; confirm it in the control panel")

func (c *Client) session(cfg Config) error {
	addr := hostAddr(cfg.Host)
	c.setStatus(false, "connecting to "+addr, "")
	var seenFP string
	tcfg := &tls.Config{
		InsecureSkipVerify: true, // self-signed host cert; pinned below (trust on first use)
		MinVersion:         tls.VersionTLS13,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no certificate")
			}
			seenFP = fingerprint(raw[0])
			if cfg.Fingerprint != "" && cfg.Fingerprint != seenFP {
				return errFingerprint
			}
			return nil
		},
	}
	d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 10 * time.Second}
	raw, err := d.Dial("tcp", addr)
	if err != nil {
		return err
	}
	if tc, ok := raw.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	conn := tls.Client(raw, tcfg)
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := conn.Handshake(); err != nil {
		c.mu.Lock()
		c.serverFP = seenFP
		c.fpMismatch = strings.Contains(err.Error(), errFingerprint.Error())
		c.mu.Unlock()
		if c.fpMismatch {
			return errFingerprint
		}
		return err
	}
	c.mu.Lock()
	c.serverFP, c.fpMismatch = seenFP, false
	if c.cfg.Fingerprint == "" {
		c.cfg.Fingerprint = seenFP
		SaveConfig(c.cfg)
	}
	c.conn = conn
	c.mu.Unlock()

	usbOK, _ := usbSupported(cfg.USBIPPath)
	wifi := wantWiFi(cfg.NetMode, addr)
	hello, _ := proto.JSONFrame(proto.MsgHello, proto.Hello{
		Proto: proto.ProtoVersion, Name: cfg.Name, Password: cfg.Password,
		OS: runtime.GOOS, Version: Version, USB: usbOK, WiFi: wifi,
		Power: c.power.Current(), MAC: macFor(raw.LocalAddr().(*net.TCPAddr).IP),
	})
	if _, err := conn.Write(hello); err != nil {
		return err
	}
	t, p, err := proto.ReadFrame(conn, nil)
	if err != nil {
		return err
	}
	var w proto.Welcome
	if t != proto.MsgWelcome || json.Unmarshal(p, &w) != nil {
		return errors.New("bad host reply")
	}
	if !w.OK {
		return fmt.Errorf("host: %s", w.Error)
	}
	host, _, _ := net.SplitHostPort(addr)
	c.resetMotion()
	c.mu.Lock()
	c.link = "ethernet"
	if wifi && len(w.UDPKey) == 32 {
		c.link = "wifi"
	}
	c.mu.Unlock()
	c.setStatus(true, "connected to "+addr, "")
	logf("connected to %s as %s (link %s)", addr, w.Name, c.link)

	stop := make(chan struct{})
	defer close(stop)
	if c.link == "wifi" {
		go c.runUDP(addr, w.UDPKey, w.UDPSession, stop)
	}
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				c.mu.Lock()
				st := c.state
				c.mu.Unlock()
				c.usb.reconcile(st, host, true)
			case <-stop:
				return
			}
		}
	}()

	buf := make([]byte, 65536)
	for {
		conn.SetReadDeadline(time.Now().Add(8 * time.Second))
		t, p, err := proto.ReadFrame(conn, buf)
		if err != nil {
			return err
		}
		inj := c.inj
		switch t {
		case proto.MsgKey:
			if inj != nil && len(p) >= 3 {
				inj.Key(proto.U16(p), int(p[2]))
			}
		case proto.MsgMove:
			if inj != nil && len(p) >= 4 {
				inj.Move(proto.I16(p), proto.I16(p[2:]))
			}
		case proto.MsgButton:
			if inj != nil && len(p) >= 3 {
				inj.Button(proto.U16(p), p[2] != 0)
			}
		case proto.MsgWheel:
			if inj != nil && len(p) >= 4 {
				inj.Wheel(proto.I16(p), proto.I16(p[2:]))
			}
		case proto.MsgMotionSync:
			if seq, m, ok := proto.ParseSync(p); ok {
				c.applyMotion(seq, m)
			}
		case proto.MsgPing:
			c.write(proto.Frame(proto.MsgPong, nil))
		case proto.MsgState:
			var st proto.State
			if json.Unmarshal(p, &st) == nil {
				c.mu.Lock()
				c.state = st
				c.mu.Unlock()
				c.usb.reconcile(st, host, true)
				c.changed()
			}
		}
	}
}

func (c *Client) write(f []byte) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("not connected")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := conn.Write(f)
	return err
}

// Request sends take/release requests to the host.
func (c *Client) Request(action, device string) error {
	f, _ := proto.JSONFrame(proto.MsgRequest, proto.Request{Action: action, Device: device})
	return c.write(f)
}

func fingerprint(der []byte) string {
	s := sha256.Sum256(der)
	h := strings.ToUpper(hex.EncodeToString(s[:]))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

// Snapshot returns a copy of the client's status for UIs.
type Snapshot struct {
	Connected    bool              `json:"connected"`
	Status       string            `json:"status"`
	Error        string            `json:"error"`
	InputError   string            `json:"input_error"`
	ServerFP     string            `json:"server_fp"`
	PinnedFP     string            `json:"pinned_fp"`
	FPMismatch   bool              `json:"fp_mismatch"`
	State        proto.State       `json:"state"`
	USBSupported bool              `json:"usb_supported"`
	USBReason    string            `json:"usb_reason"`
	USBErrors    map[string]string `json:"usb_errors"`
	Settings     PublicSettings    `json:"settings"`
	Version      string            `json:"version"`
	Link         string            `json:"link"`
	UDPActive    bool              `json:"udp_active"`
	OS           string            `json:"os"`
}

type PublicSettings struct {
	Host        string  `json:"host"`
	Name        string  `json:"name"`
	HasPassword bool    `json:"has_password"`
	Sensitivity float64 `json:"sensitivity"`
	SwapAltCmd  bool    `json:"swap_alt_cmd"`
	USBIPPath   string  `json:"usbip_path"`
	NetMode     string  `json:"net_mode"`
	AutoUpdate  bool    `json:"auto_update"`
}

func (c *Client) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok, reason := usbSupported(c.cfg.USBIPPath)
	return Snapshot{
		Connected: c.connected, Status: c.status, Error: c.lastErr, InputError: c.injErr,
		ServerFP: c.serverFP, PinnedFP: c.cfg.Fingerprint, FPMismatch: c.fpMismatch,
		State: c.state, USBSupported: ok, USBReason: reason, USBErrors: c.usb.Errors(),
		Version: Version, OS: runtime.GOOS, Link: c.link, UDPActive: time.Since(c.udpLast) < 3*time.Second,
		Settings: PublicSettings{Host: c.cfg.Host, Name: c.cfg.Name, HasPassword: c.cfg.Password != "",
			Sensitivity: c.cfg.Sensitivity, SwapAltCmd: c.cfg.SwapAltCmd, USBIPPath: c.cfg.USBIPPath,
			NetMode: c.cfg.NetMode, AutoUpdate: c.cfg.AutoUpdate},
	}
}

type SettingsUpdate struct {
	Host        *string  `json:"host"`
	Name        *string  `json:"name"`
	Password    *string  `json:"password"`
	Sensitivity *float64 `json:"sensitivity"`
	SwapAltCmd  *bool    `json:"swap_alt_cmd"`
	USBIPPath   *string  `json:"usbip_path"`
	NetMode     *string  `json:"net_mode"`
	AutoUpdate  *bool    `json:"auto_update"`
}

func (c *Client) UpdateSettings(u SettingsUpdate) error {
	c.mu.Lock()
	reconnect := false
	if u.Host != nil && strings.TrimSpace(*u.Host) != c.cfg.Host {
		c.cfg.Host = strings.TrimSpace(*u.Host)
		c.cfg.Fingerprint = "" // new host: trust on first use again
		reconnect = true
	}
	if u.Name != nil && strings.TrimSpace(*u.Name) != "" && strings.TrimSpace(*u.Name) != c.cfg.Name {
		c.cfg.Name = strings.TrimSpace(*u.Name)
		reconnect = true
	}
	if u.Password != nil && *u.Password != "" {
		c.cfg.Password = *u.Password
		reconnect = true
	}
	if u.Sensitivity != nil && *u.Sensitivity > 0 && *u.Sensitivity <= 10 {
		c.cfg.Sensitivity = *u.Sensitivity
	}
	if u.SwapAltCmd != nil {
		c.cfg.SwapAltCmd = *u.SwapAltCmd
	}
	if u.NetMode != nil && *u.NetMode != c.cfg.NetMode {
		switch *u.NetMode {
		case "auto", "wifi", "ethernet":
			c.cfg.NetMode = *u.NetMode
			reconnect = true
		}
	}
	if u.AutoUpdate != nil {
		c.cfg.AutoUpdate = *u.AutoUpdate
	}
	if u.USBIPPath != nil {
		c.cfg.USBIPPath = strings.TrimSpace(*u.USBIPPath)
	}
	if c.inj != nil {
		c.inj.SetOptions(c.cfg.Sensitivity, c.cfg.SwapAltCmd)
	}
	err := SaveConfig(c.cfg)
	c.mu.Unlock()
	if reconnect {
		c.Reconnect()
	}
	c.changed()
	return err
}

// TrustNewFingerprint accepts the host's current certificate.
func (c *Client) TrustNewFingerprint() {
	c.mu.Lock()
	c.cfg.Fingerprint = c.serverFP
	c.fpMismatch = false
	SaveConfig(c.cfg)
	c.mu.Unlock()
	c.Reconnect()
}

func (c *Client) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.cfg
}
