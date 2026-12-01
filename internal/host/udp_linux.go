//go:build linux

package host

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"net"
	"sync"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

// wifiState is the per-client Wi-Fi mode state (UDP motion channel).
type wifiState struct {
	aead    cipher.AEAD
	session uint64

	mu       sync.Mutex
	addr     *net.UDPAddr
	pingSeq  uint64
	motion   proto.Motion
	seq      uint64
	dirty    bool
	lastSeen time.Time
}

func newWiFiState() (*wifiState, []byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, nil, err
	}
	a, err := proto.NewAEAD(key)
	if err != nil {
		return nil, nil, err
	}
	var sb [8]byte
	rand.Read(sb[:])
	return &wifiState{aead: a, session: binary.BigEndian.Uint64(sb[:])}, key, nil
}

// active reports whether the client's UDP path is up.
func (w *wifiState) active() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.addr != nil && time.Since(w.lastSeen) < 5*time.Second
}

// ServeUDP receives Wi-Fi client keepalives on the client port.
func (h *Hub) ServeUDP(addr string) error {
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		return err
	}
	h.udp = pc.(*net.UDPConn)
	logf("UDP (Wi-Fi mode) on %s", addr)
	buf := make([]byte, 1500)
	for {
		n, from, err := h.udp.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		sess, ok := proto.PingSession(buf[:n])
		if !ok {
			continue
		}
		h.mu.Lock()
		c := h.udpSessions[sess]
		h.mu.Unlock()
		if c == nil {
			continue
		}
		w := c.wifi
		seq, err := proto.OpenPing(w.aead, buf[:n])
		if err != nil {
			continue
		}
		w.mu.Lock()
		if seq > w.pingSeq {
			w.pingSeq = seq
			if w.addr == nil || w.addr.String() != from.String() {
				logf("client %s: Wi-Fi UDP path from %s", c.name, from)
			}
			w.addr = from
			w.lastSeen = time.Now()
		}
		w.mu.Unlock()
	}
}

// udpSender flushes coalesced motion every 4 ms and repeats the last packet
// a few times so a lost final packet is repaired quickly.
func (h *Hub) udpSender(c *clientConn) {
	w := c.wifi
	t := time.NewTicker(4 * time.Millisecond)
	defer t.Stop()
	var last []byte
	var lastAt time.Time
	repeats := 0
	for {
		select {
		case <-c.closed:
			return
		case <-t.C:
		}
		w.mu.Lock()
		addr := w.addr
		if w.dirty {
			last = proto.SealMotion(w.aead, w.seq, w.motion)
			w.dirty = false
			repeats = 3
		} else if repeats > 0 && time.Since(lastAt) >= 12*time.Millisecond {
			repeats--
		} else {
			w.mu.Unlock()
			continue
		}
		w.mu.Unlock()
		if addr != nil && last != nil && h.udp != nil {
			h.udp.WriteToUDP(last, addr)
			lastAt = time.Now()
		}
	}
}

// sendMotion forwards motion to a client over UDP (Wi-Fi mode) or TCP.
// Caller holds h.mu.
func (h *Hub) sendMotion(c *clientConn, dx, dy, wv, wh int32) {
	if c.wifi != nil && c.wifi.active() {
		w := c.wifi
		w.mu.Lock()
		w.motion.X += int64(dx)
		w.motion.Y += int64(dy)
		w.motion.WV += int64(wv)
		w.motion.WH += int64(wh)
		w.seq++
		w.dirty = true
		w.mu.Unlock()
		return
	}
	for dx != 0 || dy != 0 {
		x, y := clamp16(dx), clamp16(dy)
		c.send(proto.PairFrame(proto.MsgMove, x, y))
		dx -= int32(x)
		dy -= int32(y)
	}
	if wv != 0 || wh != 0 {
		c.send(proto.PairFrame(proto.MsgWheel, clamp16(wv), clamp16(wh)))
	}
}

// syncMotion sends the motion state over TCP before a click (Wi-Fi mode).
func (c *clientConn) syncMotion() {
	if c.wifi == nil {
		return
	}
	w := c.wifi
	w.mu.Lock()
	seq, m := w.seq, w.motion
	w.mu.Unlock()
	if seq > 0 {
		c.send(proto.SyncFrame(seq, m))
	}
}
