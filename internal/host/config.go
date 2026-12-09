package host

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/daviied/netkvm/internal/keys"
)

const (
	TargetNext = "@next"
	TargetPrev = "@prev"
	TargetNone = "@none"
)

type Hotkey struct {
	Keys   []uint16 `json:"keys"`
	Target string   `json:"target"` // client name, @next, @prev, @none
}

type DeviceCfg struct {
	Name   string `json:"name,omitempty"`
	Mode   string `json:"mode"` // auto, input, usb, gdb, ignore
	Follow bool   `json:"follow"`
	Owner  string `json:"owner,omitempty"`

	// GDB mode (ST-Link)
	GDBPort    int    `json:"gdb_port,omitempty"`
	SerialPort int    `json:"serial_port,omitempty"`
	Baud       int    `json:"baud,omitempty"`
	Target     string `json:"target,omitempty"` // OpenOCD target, "" = auto-detect
}

type Config struct {
	PasswordSalt string                `json:"password_salt"`
	PasswordHash string                `json:"password_hash"`
	ClientPort   int                   `json:"client_port"`
	WebPort      int                   `json:"web_port"`
	Hotkeys      []Hotkey              `json:"hotkeys"`
	Devices      map[string]*DeviceCfg `json:"devices"`
	KnownClients []string              `json:"known_clients"`
	AutoUpdate   bool                  `json:"auto_update"`
	TCPMSS       int                   `json:"tcp_mss"`            // max TCP segment size; keeps USB/IP working over VPNs (0 = default)
	Logitech     map[string]*LogiCfg   `json:"logitech,omitempty"` // by device name
	Clients      map[string]*ClientCfg `json:"clients,omitempty"`  // by client name

	// Keyboard backlights (all keyboards): off after this many seconds with no
	// keyboard/mouse input (0 = never), and while the owning computer sleeps
	// unless KeepOnSleep.
	BacklightIdleSec     int  `json:"backlight_idle_sec"`
	BacklightKeepOnSleep bool `json:"backlight_keep_on_sleep"`
}

// ClientCfg is what the host remembers about a computer.
type ClientCfg struct {
	MAC    string `json:"mac,omitempty"`
	LastIP string `json:"last_ip,omitempty"`
	WoL    bool   `json:"wol"` // wake it with Wake-on-LAN on a key press or click
}

// LogiCfg holds settings for one Logitech device. Zero/nil = leave as is.
type LogiCfg struct {
	DPI            int                   `json:"dpi,omitempty"`
	SmartShiftMode int                   `json:"smartshift_mode,omitempty"`      // 1 free spin, 2 ratchet
	SmartShiftThr  int                   `json:"smartshift_threshold,omitempty"` // 1-50 auto switch, 255 off
	WheelInvert    *bool                 `json:"wheel_invert,omitempty"`
	ThumbInvert    *bool                 `json:"thumb_invert,omitempty"`
	BacklightMode  int                   `json:"backlight_mode,omitempty"` // 255 off, 1 auto, 3 manual
	BacklightLevel int                   `json:"backlight_level,omitempty"`
	FnSwap         *bool                 `json:"fn_swap,omitempty"`
	IdleOffSec     int                   `json:"idle_off_sec,omitempty"` // old per-device setting; moved to Config.BacklightIdleSec
	Buttons        map[string]LogiAction `json:"buttons,omitempty"`      // control id ("0053") or gesture_tap/up/down/left/right
}

// LogiAction is what a remapped button does. The host runs it, so it works
// the same on every computer.
type LogiAction struct {
	Type   string   `json:"type"`             // button, keys, switch
	Button uint16   `json:"button,omitempty"` // Linux BTN_* code
	Keys   []uint16 `json:"keys,omitempty"`
	Target string   `json:"target,omitempty"` // computer name, @next, @prev
}

func hashPassword(pw, saltHex string) string {
	salt, _ := hex.DecodeString(saltHex)
	k, _ := pbkdf2.Key(sha256.New, pw, salt, 120000, 32)
	return hex.EncodeToString(k)
}

func (c *Config) SetPassword(pw string) {
	s := make([]byte, 16)
	rand.Read(s)
	c.PasswordSalt = hex.EncodeToString(s)
	c.PasswordHash = hashPassword(pw, c.PasswordSalt)
}

func (c *Config) CheckPassword(pw string) bool {
	h := hashPassword(pw, c.PasswordSalt)
	return subtle.ConstantTimeCompare([]byte(h), []byte(c.PasswordHash)) == 1
}

func defaultConfig() *Config {
	c := &Config{
		ClientPort: 24850,
		AutoUpdate: true,
		TCPMSS:     1300,
		WebPort:    8080,
		Devices:    map[string]*DeviceCfg{},
		Hotkeys: []Hotkey{
			{Keys: []uint16{keys.KeyLeftCtrl, keys.KeyLeftAlt, 106}, Target: TargetNext}, // Ctrl+Alt+Right
			{Keys: []uint16{keys.KeyLeftCtrl, keys.KeyLeftAlt, 105}, Target: TargetPrev}, // Ctrl+Alt+Left
		},
	}
	pw := os.Getenv("NETKVM_PASSWORD")
	if pw == "" {
		pw = "password"
	}
	c.SetPassword(pw)
	return c
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		c := defaultConfig()
		return c, SaveConfig(path, c)
	}
	if err != nil {
		return nil, err
	}
	c := defaultConfig()
	c.Hotkeys = nil
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	if c.Devices == nil {
		c.Devices = map[string]*DeviceCfg{}
	}
	for _, l := range c.Logitech { // v0.2.2 had the idle time per Logitech keyboard
		if l != nil && l.IdleOffSec > 0 {
			if c.BacklightIdleSec == 0 {
				c.BacklightIdleSec = l.IdleOffSec
			}
			l.IdleOffSec = 0
		}
	}
	return c, nil
}

func SaveConfig(path string, c *Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
