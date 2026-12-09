//go:build linux

package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// GDB mode: the host runs OpenOCD next to an ST-Link and lets the owning
// computer reach its GDB port (and the ST-Link's serial port) over TCP.

const (
	gdbBasePort    = 3333
	serialBasePort = 5000
	internalOffset = 20000 // OpenOCD listens on localhost at gdbPort+offset
)

type gdbServer struct {
	h      *Hub
	busid  string
	cancel context.CancelFunc

	mu      sync.Mutex
	status  string
	target  string // OpenOCD target in use
	chip    string // detected device type
	logTail []string
	serIn   net.Conn // current serial client
}

func (g *gdbServer) set(f func()) {
	g.mu.Lock()
	f()
	g.mu.Unlock()
	g.h.mu.Lock()
	g.h.markDirty()
	g.h.mu.Unlock()
}

func (g *gdbServer) addLog(l string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(l) == "" {
		return
	}
	g.logTail = append(g.logTail, l)
	if len(g.logTail) > 40 {
		g.logTail = g.logTail[len(g.logTail)-40:]
	}
}

// GDBInfo is shown in the web UI and the client panel.
type GDBInfo struct {
	GDBPort    int      `json:"gdb_port"`
	SerialPort int      `json:"serial_port"`
	Baud       int      `json:"baud"`
	Target     string   `json:"target"`      // setting: "" = auto
	Active     string   `json:"active"`      // OpenOCD target in use
	Chip       string   `json:"chip"`        // detected chip
	Status     string   `json:"status"`      // running, starting, error text
	Serial     bool     `json:"serial"`      // the ST-Link has a serial port
	Log        []string `json:"log"`         // last OpenOCD lines
	Families   []string `json:"families"`    // choices for Target
	SerialBusy bool     `json:"serial_busy"` // a computer has the serial port open
}

// gdbPorts gives a device its ports the first time it enters GDB mode.
// Caller holds h.mu.
func (h *Hub) gdbPorts(dc *DeviceCfg) {
	used := map[int]bool{}
	for _, c := range h.cfg.Devices {
		if c != dc {
			used[c.GDBPort], used[c.SerialPort] = true, true
		}
	}
	if dc.GDBPort == 0 {
		for p := gdbBasePort; ; p++ {
			if !used[p] {
				dc.GDBPort = p
				break
			}
		}
		h.markSave()
	}
	if dc.SerialPort == 0 {
		for p := serialBasePort; ; p++ {
			if !used[p] {
				dc.SerialPort = p
				break
			}
		}
		h.markSave()
	}
	if dc.Baud == 0 {
		dc.Baud = 115200
		h.markSave()
	}
}

// syncGDB starts and stops GDB servers to match device modes. Caller holds h.mu.
func (h *Hub) syncGDB() {
	for id, g := range h.gdb {
		if d := h.devices[id]; d == nil || d.Mode != "gdb" {
			g.cancel()
			delete(h.gdb, id)
			logf("GDB server for %s stopped", id)
		}
	}
	for id, d := range h.devices {
		if d.Mode != "gdb" || h.gdb[id] != nil || d.unbinding || usbipStatus(id) != 0 {
			continue // still bound to USB/IP: wait for the unbind
		}
		dc := h.devCfg(d.Key)
		h.gdbPorts(dc)
		ctx, cancel := context.WithCancel(context.Background())
		g := &gdbServer{h: h, busid: id, cancel: cancel, status: "starting"}
		h.gdb[id] = g
		go g.run(ctx, dc.GDBPort, dc.SerialPort)
	}
}

// gdbInfo returns the web/client info for a device. Caller holds h.mu.
func (h *Hub) gdbInfo(d *Device) *GDBInfo {
	if d.Mode != "gdb" {
		return nil
	}
	dc := h.devCfg(d.Key)
	inf := &GDBInfo{GDBPort: dc.GDBPort, SerialPort: dc.SerialPort, Baud: dc.Baud, Target: dc.Target,
		Families: STM32Families, Status: "starting", Serial: ttyFor(d.ID) != ""}
	if g := h.gdb[d.ID]; g != nil {
		g.mu.Lock()
		inf.Status, inf.Active, inf.Chip = g.status, g.target, g.chip
		inf.Log = append([]string(nil), g.logTail...)
		inf.SerialBusy = g.serIn != nil
		g.mu.Unlock()
	}
	return inf
}

// allowed reports whether ip is the computer that owns the device.
func (h *Hub) gdbAllowed(busid, ip string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.devices[busid]
	if d == nil || d.Mode != "gdb" || d.Owner == "" {
		return false
	}
	c := h.clients[d.Owner]
	return c != nil && c.ip == ip
}

func remoteIP(c net.Conn) string {
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		return a.IP.String()
	}
	return ""
}

func (g *gdbServer) run(ctx context.Context, gdbPort, serPort int) {
	var ln net.Listener
	var err error
	for i := 0; i < 25; i++ { // the old server may still hold the port for a moment
		if ln, err = g.h.listenTCP(fmt.Sprintf(":%d", gdbPort)); err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		g.set(func() { g.status = "GDB port: " + err.Error() })
		logf("GDB %s: %v", g.busid, err)
		return
	}
	go func() { <-ctx.Done(); ln.Close() }()
	go g.proxy(ctx, ln, gdbPort+internalOffset)
	var sl net.Listener
	for i := 0; i < 25; i++ {
		if sl, err = g.h.listenTCP(fmt.Sprintf(":%d", serPort)); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err == nil {
		go func() { <-ctx.Done(); sl.Close() }()
		go g.serial(ctx, sl)
	} else {
		logf("serial port %d for %s: %v", serPort, g.busid, err)
	}
	logf("GDB server for %s on port %d (serial on %d)", g.busid, gdbPort, serPort)
	underReset := false
	for ctx.Err() == nil {
		err := g.openocd(ctx, gdbPort+internalOffset, underReset)
		if err != nil && strings.Contains(err.Error(), "unable to connect to the target") {
			underReset = !underReset // next try: the other connect method
		}
		if ctx.Err() != nil {
			return
		}
		g.set(func() { g.status = err.Error() })
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

// detect finds the chip on the ST-Link (st-info --probe).
func (g *gdbServer) detect(ctx context.Context, underReset bool) (string, string, error) {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	a := []string{"--probe"}
	if underReset {
		a = append(a, "--connect-under-reset")
	}
	out, err := exec.CommandContext(c, "st-info", a...).CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return "", "", errors.New("st-info not found: sudo apt install stlink-tools")
	}
	ps := parseSTInfo(string(out))
	serial := strings.ToUpper(readAttr(filepath.Join(sysUSB, g.busid, "serial")))
	var p *stProbe
	for i := range ps {
		if ps[i].Serial == serial || len(ps) == 1 {
			p = &ps[i]
		}
	}
	if p == nil {
		return "", "", errors.New("ST-Link not found by st-info")
	}
	if p.ChipID == 0 {
		return "", "", errors.New("unable to connect to the target: check the SWD wiring and board power, or pick the chip family")
	}
	t := stm32Targets[p.ChipID]
	if t == "" {
		return "", p.DevType, fmt.Errorf("unknown chip id 0x%03X (%s): pick the family in the web UI", p.ChipID, p.DevType)
	}
	return t, p.DevType, nil
}

// openocd runs OpenOCD until it stops. underReset holds the chip in reset
// while connecting, at a low clock (for firmware that sleeps or turns off SWD).
func (g *gdbServer) openocd(ctx context.Context, port int, underReset bool) error {
	g.h.mu.Lock()
	d := g.h.devices[g.busid]
	target, nST := "", 0
	if d != nil {
		target = g.h.devCfg(d.Key).Target
	}
	for _, x := range g.h.devices {
		if isSTLink(x.VID, x.PID) {
			nST++
		}
	}
	g.h.mu.Unlock()
	chip := ""
	if target == "" {
		g.set(func() { g.status = "detecting chip…" })
		t, dt, err := g.detect(ctx, underReset)
		if err != nil {
			return err
		}
		target, chip = t, dt
	}
	args := []string{"-f", "interface/stlink.cfg"}
	if underReset {
		args = append(args, "-c", "reset_config srst_only srst_nogate connect_assert_srst")
	}
	if serial := readAttr(filepath.Join(sysUSB, g.busid, "serial")); serial != "" && nST > 1 {
		args = append(args, "-c", "adapter serial "+serial)
	}
	args = append(args, "-f", "target/"+target+".cfg",
		"-c", "bindto 127.0.0.1", "-c", fmt.Sprintf("gdb_port %d", port),
		"-c", "telnet_port disabled", "-c", "tcl_port disabled")
	how := "starting OpenOCD…"
	if underReset {
		args = append(args, "-c", "adapter speed 480")
		how = "starting OpenOCD (connect under reset)…"
	}
	cmd := exec.CommandContext(ctx, "openocd", args...)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("openocd not found: sudo apt install openocd")
		}
		return err
	}
	g.set(func() { g.status, g.target, g.chip = how, target, chip })
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			l := sc.Text()
			g.addLog(l)
			if strings.Contains(l, "Listening on port") && strings.Contains(l, "gdb") {
				g.set(func() { g.status = "running" })
			}
		}
	}()
	err := cmd.Wait()
	pw.Close()
	g.mu.Lock()
	last := ""
	for i := len(g.logTail) - 1; i >= 0; i-- {
		if strings.HasPrefix(g.logTail[i], "Error") {
			last = g.logTail[i]
			break
		}
	}
	g.mu.Unlock()
	if last != "" {
		return fmt.Errorf("OpenOCD stopped: %s", last)
	}
	return fmt.Errorf("OpenOCD stopped: %v", err)
}

// proxy passes GDB connections from the owner computer to OpenOCD.
func (g *gdbServer) proxy(ctx context.Context, ln net.Listener, port int) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		ip := remoteIP(c)
		if !g.h.gdbAllowed(g.busid, ip) {
			logf("GDB %s: refused %s (not the owner computer)", g.busid, ip)
			c.Close()
			continue
		}
		go func() {
			defer c.Close()
			o, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
			if err != nil {
				logf("GDB %s: OpenOCD not ready: %v", g.busid, err)
				return
			}
			defer o.Close()
			if tc, ok := c.(*net.TCPConn); ok {
				tc.SetNoDelay(true)
			}
			logf("GDB %s: %s connected", g.busid, ip)
			pipe(ctx, c, o)
			logf("GDB %s: %s disconnected", g.busid, ip)
		}()
	}
}

func pipe(ctx context.Context, a, b io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	go func() { io.Copy(a, b); done <- struct{}{} }()
	go func() { io.Copy(b, a); done <- struct{}{} }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	a.Close()
	b.Close()
}

// ttyFor finds the ST-Link's virtual COM port (/dev/ttyACMx).
func ttyFor(busid string) string {
	m, _ := filepath.Glob(filepath.Join(sysUSB, busid+":1.*", "tty", "tty*"))
	if len(m) == 0 {
		return ""
	}
	return "/dev/" + filepath.Base(m[0])
}

var baudRates = map[int]uint32{1200: unix.B1200, 2400: unix.B2400, 4800: unix.B4800, 9600: unix.B9600,
	19200: unix.B19200, 38400: unix.B38400, 57600: unix.B57600, 115200: unix.B115200, 230400: unix.B230400,
	460800: unix.B460800, 921600: unix.B921600, 1000000: unix.B1000000, 2000000: unix.B2000000}

func openSerial(path string, baud int) (*os.File, error) {
	b, ok := baudRates[baud]
	if !ok {
		return nil, fmt.Errorf("unsupported baud rate %d", baud)
	}
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	fd := int(f.Fd())
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		f.Close()
		return nil, err
	}
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON | unix.IXOFF
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CBAUD | unix.CRTSCTS
	t.Cflag |= unix.CS8 | unix.CREAD | unix.CLOCAL | b
	t.Ispeed, t.Ospeed = b, b
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, t); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// serial passes one TCP connection at a time to the ST-Link's serial port.
func (g *gdbServer) serial(ctx context.Context, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		ip := remoteIP(c)
		if !g.h.gdbAllowed(g.busid, ip) {
			logf("serial %s: refused %s (not the owner computer)", g.busid, ip)
			c.Close()
			continue
		}
		g.mu.Lock()
		busy := g.serIn != nil
		g.mu.Unlock()
		if busy {
			c.Write([]byte("NetKVM: serial port already in use\r\n"))
			c.Close()
			continue
		}
		g.h.mu.Lock()
		baud := 115200
		if d := g.h.devices[g.busid]; d != nil {
			baud = g.h.devCfg(d.Key).Baud
		}
		g.h.mu.Unlock()
		path := ttyFor(g.busid)
		if path == "" {
			c.Write([]byte("NetKVM: this ST-Link has no serial port\r\n"))
			c.Close()
			continue
		}
		f, err := openSerial(path, baud)
		if err != nil {
			c.Write([]byte("NetKVM: " + err.Error() + "\r\n"))
			c.Close()
			continue
		}
		g.set(func() { g.serIn = c })
		logf("serial %s: %s connected (%s, %d baud)", g.busid, ip, path, baud)
		go func() {
			pipe(ctx, c, f)
			g.set(func() { g.serIn = nil })
			logf("serial %s: %s disconnected", g.busid, ip)
		}()
	}
}

// dropSerial drops the serial connection (e.g. after a baud change).
func (g *gdbServer) dropSerial() {
	g.mu.Lock()
	c := g.serIn
	g.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// restart makes OpenOCD start again with new settings.
func (h *Hub) restartGDB(busid string) {
	if g := h.gdb[busid]; g != nil {
		g.cancel()
		delete(h.gdb, busid)
	}
	h.syncGDB()
}
