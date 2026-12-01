package client

import (
	"net"
	"sync"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

// motionState applies Wi-Fi mode motion totals exactly once, in order.
type motionState struct {
	mu      sync.Mutex
	lastSeq uint64
	applied proto.Motion
}

func (c *Client) applyMotion(seq uint64, m proto.Motion) {
	ms := &c.motion
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if seq <= ms.lastSeq {
		return
	}
	dx, dy := m.X-ms.applied.X, m.Y-ms.applied.Y
	wv, wh := m.WV-ms.applied.WV, m.WH-ms.applied.WH
	ms.lastSeq, ms.applied = seq, m
	inj := c.inj
	if inj == nil {
		return
	}
	for dx != 0 || dy != 0 {
		x, y := clamp64(dx), clamp64(dy)
		inj.Move(x, y)
		dx -= int64(x)
		dy -= int64(y)
	}
	for wv != 0 || wh != 0 {
		v, h := clamp64(wv), clamp64(wh)
		inj.Wheel(v, h)
		wv -= int64(v)
		wh -= int64(h)
	}
}

func (c *Client) resetMotion() {
	c.motion.mu.Lock()
	c.motion.lastSeq, c.motion.applied = 0, proto.Motion{}
	c.motion.mu.Unlock()
}

func clamp64(v int64) int16 {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(v)
}

// ownsInput reports whether this client currently has a keyboard/mouse.
func (c *Client) ownsInput() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, d := range c.state.Devices {
		if d.Kind == "input" && d.Owner == c.state.You && d.Owner != "" {
			return true
		}
	}
	return false
}

// runUDP keeps the Wi-Fi UDP path open until stop closes.
// While this client has the mouse it sends a tiny packet every 50 ms; this
// stops the Wi-Fi radio from going into power save, which otherwise adds
// 50-200 ms latency spikes.
func (c *Client) runUDP(addr string, key []byte, session uint64, stop <-chan struct{}) {
	aead, err := proto.NewAEAD(key)
	if err != nil {
		return
	}
	raddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return
	}
	uc, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		logf("Wi-Fi UDP: %v", err)
		return
	}
	defer uc.Close()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, err := uc.Read(buf)
			if err != nil {
				select {
				case <-stop:
					return
				default:
				}
				time.Sleep(100 * time.Millisecond) // e.g. ICMP unreachable; keep going
				continue
			}
			seq, m, err := proto.OpenMotion(aead, buf[:n])
			if err != nil {
				continue
			}
			c.mu.Lock()
			c.udpLast = time.Now()
			c.mu.Unlock()
			c.applyMotion(seq, m)
		}
	}()
	var seq uint64
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	tick := 0
	for {
		if tick%20 == 0 || c.ownsInput() {
			seq++
			uc.Write(proto.SealPing(aead, session, seq))
		}
		tick++
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}

// wantWiFi decides whether to use Wi-Fi mode for a connection to addr.
func wantWiFi(mode, addr string) bool {
	switch mode {
	case "wifi":
		return true
	case "ethernet":
		return false
	}
	return onWireless(addr)
}

// onWireless reports whether the route to addr leaves through a Wi-Fi adapter.
func onWireless(addr string) bool {
	uc, err := net.Dial("udp", addr)
	if err != nil {
		return false
	}
	local := uc.LocalAddr().(*net.UDPAddr).IP
	uc.Close()
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.Equal(local) {
				return isWireless(ifc.Name)
			}
		}
	}
	return false
}
