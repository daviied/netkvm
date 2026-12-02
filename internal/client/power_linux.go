//go:build linux

package client

import (
	"github.com/godbus/dbus/v5"
)

// watchPower listens to logind (sleep) and the desktop (screen off) on D-Bus.
func watchPower(p *powerTracker) error {
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	sys.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.login1.Manager"), dbus.WithMatchMember("PrepareForSleep"))
	ch := make(chan *dbus.Signal, 16)
	sys.Signal(ch)

	// The session bus is missing when the client runs without a desktop.
	if ses, err := dbus.ConnectSessionBus(); err == nil {
		// GNOME: display power (0 on, 3 off).
		ses.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
			dbus.WithMatchObjectPath("/org/gnome/Mutter/DisplayConfig"), dbus.WithMatchMember("PropertiesChanged"))
		// Other desktops: screen saver / blanking.
		ses.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.ScreenSaver"), dbus.WithMatchMember("ActiveChanged"))
		ses.AddMatchSignal(dbus.WithMatchInterface("org.gnome.ScreenSaver"), dbus.WithMatchMember("ActiveChanged"))
		ses.Signal(ch)
	}
	gnome := false
	for s := range ch {
		switch s.Name {
		case "org.freedesktop.login1.Manager.PrepareForSleep":
			if len(s.Body) == 1 {
				if v, ok := s.Body[0].(bool); ok {
					p.Sleep(v)
				}
			}
		case "org.freedesktop.DBus.Properties.PropertiesChanged":
			if len(s.Body) >= 2 {
				if ch, ok := s.Body[1].(map[string]dbus.Variant); ok {
					if v, ok := ch["PowerSaveMode"]; ok {
						if mode, ok := v.Value().(int32); ok {
							gnome = true
							p.ScreenOff(mode != 0)
						}
					}
				}
			}
		case "org.freedesktop.ScreenSaver.ActiveChanged", "org.gnome.ScreenSaver.ActiveChanged":
			if gnome {
				continue // GNOME reports the real display state above
			}
			if len(s.Body) == 1 {
				if v, ok := s.Body[0].(bool); ok {
					p.ScreenOff(v)
				}
			}
		}
	}
	return nil
}
