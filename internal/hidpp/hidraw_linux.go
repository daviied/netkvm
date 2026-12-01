//go:build linux

package hidpp

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Hidraw is a HID++ channel over a Linux hidraw node. Replies are matched to
// requests; everything else (device events, receiver notifications) goes to
// OnEvent. The kernel driver uses the same node with another software id.
type Hidraw struct {
	Path    string
	OnEvent func(msg []byte)

	f      *os.File
	reqMu  sync.Mutex
	mu     sync.Mutex
	wait   *waiter
	closed chan struct{}
}

type waiter struct {
	dev, feat, fnsw byte
	res             chan result
}

type result struct {
	data []byte
	err  error
}

var ErrTimeout = errors.New("HID++ request timed out")
var ErrClosed = errors.New("HID++ node closed")

func OpenHidraw(path string) (*Hidraw, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	h := &Hidraw{Path: path, f: f, closed: make(chan struct{})}
	go h.readLoop()
	return h, nil
}

func (h *Hidraw) Close() { h.f.Close() }

func (h *Hidraw) Done() <-chan struct{} { return h.closed }

func (h *Hidraw) readLoop() {
	defer close(h.closed)
	buf := make([]byte, 64)
	for {
		n, err := h.f.Read(buf)
		if err != nil {
			return
		}
		h.dispatch(append([]byte(nil), buf[:n]...))
	}
}

func (h *Hidraw) dispatch(m []byte) {
	if len(m) < 4 || (m[0] != ReportShort && m[0] != ReportLong) {
		return
	}
	h.mu.Lock()
	w := h.wait
	h.mu.Unlock()
	if w != nil && m[1] == w.dev {
		switch {
		case len(m) >= 6 && (m[2] == 0xFF || m[2] == 0x8F) && m[3] == w.feat && m[4] == w.fnsw:
			select {
			case w.res <- result{err: Error{Code: m[5], V1: m[2] == 0x8F}}:
			default:
			}
			return
		case m[2] == w.feat && m[3] == w.fnsw:
			d := make([]byte, 16)
			copy(d, m[4:])
			select {
			case w.res <- result{data: d}:
			default:
			}
			return
		}
	}
	if h.OnEvent != nil {
		h.OnEvent(m)
	}
}

// Request sends a HID++ 2.0 request (long report). A stalled write (EPIPE)
// is retried once.
func (h *Hidraw) Request(dev, feat, fn byte, params ...byte) ([]byte, error) {
	r, err := h.send(ReportLong, dev, feat, fn<<4|SwID, params)
	if errors.Is(err, syscall.EPIPE) {
		time.Sleep(50 * time.Millisecond)
		r, err = h.send(ReportLong, dev, feat, fn<<4|SwID, params)
	}
	return r, err
}

// Register reads (sub 0x81) or writes (sub 0x80) a HID++ 1.0 register.
func (h *Hidraw) Register(dev, sub, addr byte, params ...byte) ([]byte, error) {
	return h.send(ReportShort, dev, sub, addr, params)
}

func (h *Hidraw) send(rid, dev, feat, fnsw byte, params []byte) ([]byte, error) {
	h.reqMu.Lock()
	defer h.reqMu.Unlock()
	w := &waiter{dev: dev, feat: feat, fnsw: fnsw, res: make(chan result, 1)}
	h.mu.Lock()
	h.wait = w
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.wait = nil
		h.mu.Unlock()
	}()
	msg := make([]byte, 20)
	if rid == ReportShort {
		msg = msg[:7]
	}
	msg[0], msg[1], msg[2], msg[3] = rid, dev, feat, fnsw
	copy(msg[4:], params)
	if _, err := h.f.Write(msg); err != nil {
		return nil, err
	}
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case r := <-w.res:
		return r.data, r.err
	case <-t.C:
		return nil, ErrTimeout
	case <-h.closed:
		return nil, ErrClosed
	}
}

// Node is a hidraw node of a Logitech device that speaks HID++.
type Node struct {
	Path     string
	BusID    string // USB device, e.g. 9-8.3.2
	Product  string // USB product id, lower-case hex
	Name     string
	Receiver bool
}

var ifaceRe = regexp.MustCompile(`^(\d+-[\d.]+):\d+\.\d+$`)

// FindNodes lists HID++ capable hidraw nodes of Logitech USB devices. Nodes
// that the receiver driver makes for each paired device are skipped: the
// receiver's own node reaches all of them.
func FindNodes() []Node {
	var out []Node
	paths, _ := filepath.Glob("/sys/class/hidraw/hidraw*")
	for _, p := range paths {
		dev, err := filepath.EvalSymlinks(filepath.Join(p, "device"))
		if err != nil {
			continue
		}
		m := ifaceRe.FindStringSubmatch(filepath.Base(filepath.Dir(dev)))
		if m == nil {
			continue
		}
		ue, _ := os.ReadFile(filepath.Join(dev, "uevent"))
		var hidID, name string
		for _, l := range strings.Split(string(ue), "\n") {
			if v, ok := strings.CutPrefix(l, "HID_ID="); ok {
				hidID = strings.ToLower(v)
			}
			if v, ok := strings.CutPrefix(l, "HID_NAME="); ok {
				name = v
			}
		}
		parts := strings.Split(hidID, ":")
		if len(parts) != 3 || !strings.HasSuffix(parts[1], "046d") {
			continue
		}
		rd, _ := os.ReadFile(filepath.Join(dev, "report_descriptor"))
		if !bytes.Contains(rd, []byte{0x85, ReportLong}) || !bytes.Contains(rd, []byte{0x06, 0x00, 0xFF}) {
			continue
		}
		pid := parts[2][len(parts[2])-4:]
		out = append(out, Node{
			Path: "/dev/" + filepath.Base(p), BusID: m[1], Product: pid, Name: name,
			Receiver: strings.Contains(strings.ToLower(name), "receiver") || receiverPIDs[pid],
		})
	}
	return out
}

var receiverPIDs = map[string]bool{"c52b": true, "c532": true, "c534": true, "c539": true, "c53a": true,
	"c53f": true, "c547": true, "c548": true, "c52f": true, "c531": true}
