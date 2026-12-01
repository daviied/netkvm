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
	Mode   string `json:"mode"` // auto, input, usb, ignore
	Follow bool   `json:"follow"`
	Owner  string `json:"owner,omitempty"`
}

type Config struct {
	PasswordSalt string                `json:"password_salt"`
	PasswordHash string                `json:"password_hash"`
	ClientPort   int                   `json:"client_port"`
	WebPort      int                   `json:"web_port"`
	Hotkeys      []Hotkey              `json:"hotkeys"`
	Devices      map[string]*DeviceCfg `json:"devices"`
	KnownClients []string              `json:"known_clients"`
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
