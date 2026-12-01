//go:build linux

package host

import (
	"context"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// listenTCP opens a TCP listener whose connections use at most mss bytes per
// segment. VPN links often have a smaller MTU than Ethernet and some routers
// drop large packets instead of reporting it (a "PMTU black hole"). Bulk
// USB/IP transfers then stall. A smaller MSS avoids this. 0 = system default.
func (h *Hub) listenTCP(addr string) (net.Listener, error) {
	h.mu.Lock()
	mss := h.cfg.TCPMSS
	h.mu.Unlock()
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		if mss <= 0 {
			return nil
		}
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_MAXSEG, mss)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	return lc.Listen(context.Background(), "tcp", addr)
}
