//go:build linux

package host

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Client power states (see proto.Hello.Power).
const (
	powerActive    = "active"
	powerScreenOff = "screen_off"
	powerSleep     = "sleep"
)

// offlineGrace keeps lights on while a client only reconnects.
const offlineGrace = 15 * time.Second

// ownerDark reports whether the computer that owns a USB device (a receiver)
// sleeps, has its screen off, or is gone. Keyboard backlights go off then.
func (h *Hub) ownerDark(busid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.devices[busid]
	if d == nil || d.Owner == "" {
		return false
	}
	if c := h.clients[d.Owner]; c != nil {
		return c.power == powerSleep || c.power == powerScreenOff
	}
	since, ok := h.offline[d.Owner]
	if !ok {
		since = h.started
	}
	return time.Since(since) > offlineGrace
}

// touched records keyboard/mouse input. Caller holds h.mu.
func (h *Hub) touched() {
	h.lastInput = time.Now()
	if h.logi != nil && (h.logi.idleDark.Load() || h.usbIdleAny.Load()) {
		h.logi.wake()
	}
}

// idleFor is how long no keyboard/mouse input came in.
func (h *Hub) idleFor() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.lastInput
	if t.IsZero() {
		t = h.started
	}
	return time.Since(t)
}

// powerChanged runs when a client's power state, connection or a device's
// owner changes. Caller holds h.mu.
func (h *Hub) powerChanged() {
	if h.logi != nil {
		h.logi.poke()
	}
}

// maybeWake sends Wake-on-LAN to a sleeping owner on a key press or click.
// Caller holds h.mu.
func (h *Hub) maybeWake(owner string) {
	if owner == "" {
		return
	}
	if c := h.clients[owner]; c != nil && c.power != powerSleep {
		return
	}
	cc := h.cfg.Clients[owner]
	if cc == nil || !cc.WoL || cc.MAC == "" || time.Since(h.wolSent[owner]) < 5*time.Second {
		return
	}
	h.wolSent[owner] = time.Now()
	mac, ip := cc.MAC, cc.LastIP
	go func() {
		if err := sendWoL(mac, ip); err != nil {
			logf("wake-on-LAN %s: %v", owner, err)
		} else {
			logf("wake-on-LAN sent to %s (%s)", owner, mac)
		}
	}()
}

func magicPacket(mac string) ([]byte, error) {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return nil, fmt.Errorf("bad MAC %q", mac)
	}
	p := bytes.Repeat([]byte{0xFF}, 6)
	for i := 0; i < 16; i++ {
		p = append(p, hw...)
	}
	return p, nil
}

// sendWoL broadcasts a magic packet on the LAN and to the client's last
// subnet (routers often drop the latter, so WoL is reliable on the same LAN).
func sendWoL(mac, lastIP string) error {
	pkt, err := magicPacket(mac)
	if err != nil {
		return err
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		c.Control(func(fd uintptr) { serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1) })
		return serr
	}}
	pc, err := lc.ListenPacket(context.Background(), "udp4", ":0")
	if err != nil {
		return err
	}
	defer pc.Close()
	targets := []string{"255.255.255.255:9"}
	if ip := net.ParseIP(lastIP).To4(); ip != nil {
		targets = append(targets, fmt.Sprintf("%d.%d.%d.255:9", ip[0], ip[1], ip[2]), lastIP+":9")
	}
	var last error
	sent := 0
	for _, t := range targets {
		a, err := net.ResolveUDPAddr("udp4", t)
		if err != nil {
			continue
		}
		if _, err := pc.WriteTo(pkt, a); err != nil {
			last = err
		} else {
			sent++
		}
	}
	if sent == 0 {
		return last
	}
	return nil
}
