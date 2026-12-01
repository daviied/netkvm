package client

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	Host        string  `json:"host"` // host or host:port
	Password    string  `json:"password"`
	Name        string  `json:"name"`
	Fingerprint string  `json:"fingerprint"` // pinned host TLS fingerprint
	Sensitivity float64 `json:"sensitivity"`
	SwapAltCmd  bool    `json:"swap_alt_cmd"`
	USBIPPath   string  `json:"usbip_path"`
	NetMode     string  `json:"net_mode"` // auto, wifi, ethernet
	AutoUpdate  bool    `json:"auto_update"`
	UIPort      int     `json:"ui_port"`
	Token       string  `json:"token"` // local control panel token
}

func ConfigDir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "netkvm")
}

func ConfigPath() string { return filepath.Join(ConfigDir(), "client.json") }

func LoadConfig() *Config {
	c := &Config{Sensitivity: 1, UIPort: 24851, AutoUpdate: true}
	if b, err := os.ReadFile(ConfigPath()); err == nil {
		json.Unmarshal(b, c)
	}
	if c.Name == "" {
		c.Name, _ = os.Hostname()
	}
	if c.Sensitivity <= 0 {
		c.Sensitivity = 1
	}
	if c.NetMode == "" {
		c.NetMode = "auto"
	}
	if c.UIPort == 0 {
		c.UIPort = 24851
	}
	if c.Token == "" {
		b := make([]byte, 16)
		rand.Read(b)
		c.Token = hex.EncodeToString(b)
		SaveConfig(c)
	}
	return c
}

func SaveConfig(c *Config) error {
	os.MkdirAll(ConfigDir(), 0o700)
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := ConfigPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, ConfigPath())
}
