package client

import (
	"sync"
	"time"

	"github.com/daviied/netkvm/internal/proto"
)

// usbManager attaches USB/IP devices the host assigns to this client.
type usbManager struct {
	mu        sync.Mutex
	usbipPath func() string
	attached  map[string]string // busid -> local port
	busy      map[string]bool
	lastTry   map[string]time.Time
	errs      map[string]string
}

func newUSBManager(path func() string) *usbManager {
	return &usbManager{usbipPath: path, attached: map[string]string{}, busy: map[string]bool{},
		lastTry: map[string]time.Time{}, errs: map[string]string{}}
}

func (u *usbManager) Errors() map[string]string {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := map[string]string{}
	for k, v := range u.errs {
		out[k] = v
	}
	return out
}

func (u *usbManager) reconcile(st proto.State, host string, connected bool) {
	path := u.usbipPath()
	if ok, _ := usbSupported(path); !ok {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	mine := map[string]bool{}
	for _, d := range st.Devices {
		if d.Kind != "usb" {
			continue
		}
		id := d.ID
		if connected && d.Owner == st.You {
			mine[id] = true
			if d.AttachedTo != st.You && !u.busy[id] && time.Since(u.lastTry[id]) > 3*time.Second {
				u.busy[id] = true
				u.lastTry[id] = time.Now()
				old := u.attached[id]
				go func() {
					if old != "" {
						usbDetach(path, old) // stale local port
					}
					port, err := usbAttach(path, host, id)
					u.mu.Lock()
					defer u.mu.Unlock()
					u.busy[id] = false
					if err != nil {
						u.errs[id] = err.Error()
						logf("USB attach %s: %v", id, err)
						delete(u.attached, id)
						return
					}
					delete(u.errs, id)
					u.attached[id] = port
					logf("USB %s attached (local port %s)", id, port)
				}()
			}
		}
	}
	for id, port := range u.attached {
		if !mine[id] && !u.busy[id] {
			delete(u.attached, id)
			delete(u.errs, id)
			go usbDetach(path, port)
		}
	}
}
