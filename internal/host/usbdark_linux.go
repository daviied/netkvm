//go:build linux

package host

import (
	"os"
	"path/filepath"
	"time"
)

// darkReason says why keyboard backlights of a device (busid) should be off
// now: its computer sleeps / has the screen off, or no input came for the
// idle time. "" = on. Applies to every keyboard.
func (h *Hub) darkReason(busid string) string {
	h.mu.Lock()
	keep, idle := h.cfg.BacklightKeepOnSleep, h.cfg.BacklightIdleSec
	h.mu.Unlock()
	if !keep && h.ownerDark(busid) {
		return "computer asleep or screen off"
	}
	if idle > 0 && h.idleFor() >= time.Duration(idle)*time.Second {
		return "idle"
	}
	return ""
}

// usbSuspend lets the kernel put a USB device in selective suspend (on) or
// keeps it awake (off). A suspended keyboard turns its backlight off, as it
// does when a PC sleeps, and wakes itself on a key press.
func usbSuspend(busid string, on bool) error {
	p := filepath.Join(sysUSB, busid, "power")
	if !on {
		return writeAttr(p+"/control", "on")
	}
	writeAttr(p+"/autosuspend_delay_ms", "2000")
	return writeAttr(p+"/control", "auto")
}

// syncUSBDark suspends plain USB keyboards (not HID++ receivers, in skip)
// while their backlight should be off. It returns whether any is off only
// for idleness (then the next touch must wake it quickly).
func (h *Hub) syncUSBDark(skip map[string]bool) (idle bool) {
	type kb struct {
		name string
		live bool
	}
	h.mu.Lock()
	list := map[string]kb{}
	for id, d := range h.devices {
		if d.Mode == "input" && d.kbd && !skip[id] {
			list[id] = kb{d.Name, true}
		}
	}
	for id, on := range h.usbDark {
		if _, ok := list[id]; !ok && on {
			list[id] = kb{id, false} // no longer a plain input keyboard: wake it
		}
	}
	h.mu.Unlock()
	for id, k := range list {
		reason := ""
		if k.live {
			reason = h.darkReason(id)
		}
		on := reason != ""
		idle = idle || reason == "idle"
		h.mu.Lock()
		cur, known := h.usbDark[id]
		wasIdle := h.usbIdle[id]
		if known && cur == on {
			h.usbIdle[id] = reason == "idle"
			h.mu.Unlock()
			continue
		}
		h.mu.Unlock()
		if _, err := os.Stat(filepath.Join(sysUSB, id)); err == nil {
			if err := usbSuspend(id, on); err != nil {
				logf("keyboard %s: USB power: %v", k.name, err)
				continue
			}
			if on && reason != "idle" {
				logf("keyboard %s: sleeping (%s)", k.name, reason)
			} else if !on && cur && !wasIdle {
				logf("keyboard %s: awake", k.name)
			}
		}
		h.mu.Lock()
		if k.live {
			h.usbDark[id], h.usbIdle[id] = on, reason == "idle"
		} else {
			delete(h.usbDark, id)
			delete(h.usbIdle, id)
		}
		h.mu.Unlock()
	}
	return idle
}
