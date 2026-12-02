package client

import (
	"net"
	"sync"

	"github.com/daviied/netkvm/internal/proto"
)

// Power states sent to the host. The host turns keyboard backlights off
// while the computer that owns them sleeps or has its screen off.
const (
	PowerActive    = "active"
	PowerScreenOff = "screen_off"
	PowerSleep     = "sleep"
)

// powerTracker combines sleep and display events into one state.
type powerTracker struct {
	mu        sync.Mutex
	sleeping  bool
	screenOff bool
	onChange  func(string)
}

func (p *powerTracker) state() string {
	switch {
	case p.sleeping:
		return PowerSleep
	case p.screenOff:
		return PowerScreenOff
	}
	return PowerActive
}

func (p *powerTracker) set(sleeping, screenOff *bool) {
	p.mu.Lock()
	old := p.state()
	if sleeping != nil {
		p.sleeping = *sleeping
		if !*sleeping {
			p.screenOff = false // resume turns the screen on
		}
	}
	if screenOff != nil {
		p.screenOff = *screenOff
	}
	now := p.state()
	cb := p.onChange
	p.mu.Unlock()
	if now != old && cb != nil {
		cb(now)
	}
}

func (p *powerTracker) Sleep(on bool)     { p.set(&on, nil) }
func (p *powerTracker) ScreenOff(on bool) { p.set(nil, &on) }

func (p *powerTracker) Current() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state()
}

// StartPowerWatch reports this computer's sleep and screen state to the host.
func (c *Client) StartPowerWatch() {
	c.power.onChange = func(s string) {
		logf("power: %s", s)
		f, _ := proto.JSONFrame(proto.MsgRequest, proto.Request{Action: "power", Power: s})
		c.write(f) // not connected: sent in the next Hello
	}
	go func() {
		if err := watchPower(&c.power); err != nil {
			logf("power events unavailable: %v", err)
		}
	}()
}

// macFor returns the MAC address of the interface that has ip (for Wake-on-LAN).
func macFor(ip net.IP) string {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) && len(i.HardwareAddr) == 6 {
				return i.HardwareAddr.String()
			}
		}
	}
	return ""
}
