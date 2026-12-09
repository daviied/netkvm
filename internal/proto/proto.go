// Package proto defines the NetKVM host<->client wire protocol.
//
// Every message is a frame: [type u8][length u16 BE][payload].
// Input messages use small fixed binary payloads for low latency.
// Control messages use JSON payloads.
package proto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

const (
	ProtoVersion = 1
	DefaultPort  = 24850 // host control/input port (TLS)
	USBIPPort    = 3240  // standard USB/IP port
)

// Message types.
const (
	MsgHello   byte = 1 // client->host JSON Hello
	MsgWelcome byte = 2 // host->client JSON Welcome
	MsgState   byte = 3 // host->client JSON State
	MsgRequest byte = 4 // client->host JSON Request

	MsgKey    byte = 10 // code u16, value u8 (0 up, 1 down, 2 repeat)
	MsgMove   byte = 11 // dx i16, dy i16
	MsgButton byte = 12 // code u16, value u8
	MsgWheel  byte = 13 // v i16, h i16 (120 units = one notch)

	MsgMotionSync byte = 14 // seq u64 + Motion (Wi-Fi mode, sent before buttons)

	MsgPing byte = 30
	MsgPong byte = 31
)

type Hello struct {
	Proto    int    `json:"proto"`
	Name     string `json:"name"`
	Password string `json:"password"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	USB      bool   `json:"usb"`             // client can attach USB/IP devices
	WiFi     bool   `json:"wifi,omitempty"`  // client wants Wi-Fi mode (UDP motion)
	Power    string `json:"power,omitempty"` // active, screen_off, sleep
	MAC      string `json:"mac,omitempty"`   // of the interface that reaches the host (Wake-on-LAN)
}

type Welcome struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Name  string `json:"name,omitempty"`

	// Wi-Fi mode: key for UDP packets and session id.
	UDPKey     []byte `json:"udp_key,omitempty"`
	UDPSession uint64 `json:"udp_session,omitempty"`
}

type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // "input", "usb" or "gdb"
	Owner      string `json:"owner"`
	AttachedTo string `json:"attached_to,omitempty"`
	Follow     bool   `json:"follow"`
	VID        string `json:"vid"`
	PID        string `json:"pid"`
	Keyboard   bool   `json:"keyboard,omitempty"`

	// GDB mode: ports on the host and server status.
	GDBPort    int    `json:"gdb_port,omitempty"`
	SerialPort int    `json:"serial_port,omitempty"`
	Status     string `json:"status,omitempty"`
}

type Client struct {
	Name   string `json:"name"`
	OS     string `json:"os"`
	Addr   string `json:"addr"`
	Online bool   `json:"online"`
	USB    bool   `json:"usb"`
	Power  string `json:"power,omitempty"` // active, screen_off, sleep (online clients)
	MAC    string `json:"mac,omitempty"`
	WoL    bool   `json:"wol"` // host wakes it with Wake-on-LAN on a key press
}

type State struct {
	You     string   `json:"you"`
	Devices []Device `json:"devices"`
	Clients []Client `json:"clients"`
}

// Request actions: "take", "release", "take_all", "release_all", "power".
type Request struct {
	Action string `json:"action"`
	Device string `json:"device,omitempty"`
	Power  string `json:"power,omitempty"` // for "power"
}

var ErrFrameTooBig = errors.New("frame too big")

// Frame builds a complete frame.
func Frame(t byte, p []byte) []byte {
	b := make([]byte, 3+len(p))
	b[0] = t
	binary.BigEndian.PutUint16(b[1:], uint16(len(p)))
	copy(b[3:], p)
	return b
}

func JSONFrame(t byte, v any) ([]byte, error) {
	p, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(p) > 0xffff {
		return nil, ErrFrameTooBig
	}
	return Frame(t, p), nil
}

func KeyFrame(t byte, code uint16, value byte) []byte {
	return []byte{t, 0, 3, byte(code >> 8), byte(code), value}
}

func PairFrame(t byte, a, b int16) []byte {
	return []byte{t, 0, 4, byte(uint16(a) >> 8), byte(a), byte(uint16(b) >> 8), byte(b)}
}

// ReadFrame reads one frame. buf is reused when large enough.
func ReadFrame(r io.Reader, buf []byte) (byte, []byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := int(binary.BigEndian.Uint16(h[1:]))
	if cap(buf) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return h[0], buf, nil
}

func U16(p []byte) uint16 { return binary.BigEndian.Uint16(p) }
func I16(p []byte) int16  { return int16(binary.BigEndian.Uint16(p)) }
