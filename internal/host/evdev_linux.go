//go:build linux

package host

import (
	"encoding/binary"
	"os"

	"golang.org/x/sys/unix"
)

const (
	evSyn = 0
	evKey = 1
	evRel = 2

	relX        = 0
	relY        = 1
	relHWheel   = 6
	relWheel    = 8
	relWheelHR  = 11
	relHWheelHR = 12

	eviocgrab = 0x40044590
)

type rawEvent struct {
	Type  uint16
	Code  uint16
	Value int32
}

// nodeReader reads one grabbed evdev node.
type nodeReader struct {
	event string
	f     *os.File
	hiRes bool
	// accumulated per SYN_REPORT
	dx, dy, wv, wh int32
}

func openNode(event string, hiRes bool) (*nodeReader, error) {
	f, err := os.OpenFile("/dev/input/"+event, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	rc, err := f.SyscallConn()
	if err != nil {
		f.Close()
		return nil, err
	}
	var ierr error
	if err := rc.Control(func(fd uintptr) { ierr = unix.IoctlSetInt(int(fd), eviocgrab, 1) }); err != nil {
		ierr = err
	}
	if ierr != nil {
		f.Close()
		return nil, ierr
	}
	return &nodeReader{event: event, f: f, hiRes: hiRes}, nil
}

func (n *nodeReader) Close() { n.f.Close() }

// run reads events until error, calling fn with each batch.
func (n *nodeReader) run(fn func(n *nodeReader, evs []rawEvent)) error {
	const sz = 24 // struct input_event on 64-bit
	buf := make([]byte, sz*64)
	evs := make([]rawEvent, 0, 64)
	for {
		r, err := n.f.Read(buf)
		if err != nil {
			return err
		}
		evs = evs[:0]
		for i := 0; i+sz <= r; i += sz {
			evs = append(evs, rawEvent{
				Type:  binary.LittleEndian.Uint16(buf[i+16:]),
				Code:  binary.LittleEndian.Uint16(buf[i+18:]),
				Value: int32(binary.LittleEndian.Uint32(buf[i+20:])),
			})
		}
		fn(n, evs)
	}
}
