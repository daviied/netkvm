package client

import (
	"sync"

	"github.com/daviied/netkvm/internal/keys"
)

// rawInjector is implemented per OS. Codes are Linux evdev codes.
type rawInjector interface {
	Key(code uint16, value int) // 0 up, 1 down, 2 repeat
	Move(dx, dy int32)
	Button(code uint16, down bool)
	Wheel(v, h int32) // 120 units per notch
	Close()
}

// Injector tracks held keys/buttons so they can be released on disconnect,
// and applies client-side options.
type Injector struct {
	mu       sync.Mutex
	raw      rawInjector
	keys     map[uint16]bool
	btns     map[uint16]bool
	sens     float64
	swap     bool
	fx, fy   float64
	mappedKy map[uint16]uint16 // original -> sent code (so swap changes don't strand keys)
}

func NewInjector() (*Injector, error) {
	r, err := newRawInjector()
	if err != nil {
		return nil, err
	}
	return &Injector{raw: r, keys: map[uint16]bool{}, btns: map[uint16]bool{}, sens: 1, mappedKy: map[uint16]uint16{}}, nil
}

func (in *Injector) SetOptions(sens float64, swap bool) {
	in.mu.Lock()
	in.sens, in.swap = sens, swap
	in.mu.Unlock()
}

func (in *Injector) Key(code uint16, value int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	sent := code
	if value == 0 {
		if m, ok := in.mappedKy[code]; ok {
			sent = m
			delete(in.mappedKy, code)
		} else if !in.keys[code] {
			return
		}
		delete(in.keys, code)
	} else {
		if in.swap {
			sent = keys.SwapAltMeta(code)
		}
		if value == 1 {
			in.mappedKy[code] = sent
			in.keys[code] = true
		} else if m, ok := in.mappedKy[code]; ok {
			sent = m
		}
	}
	in.raw.Key(sent, value)
}

func (in *Injector) Move(dx, dy int16) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.sens == 1 {
		in.raw.Move(int32(dx), int32(dy))
		return
	}
	in.fx += float64(dx) * in.sens
	in.fy += float64(dy) * in.sens
	ix, iy := int32(in.fx), int32(in.fy)
	in.fx -= float64(ix)
	in.fy -= float64(iy)
	if ix != 0 || iy != 0 {
		in.raw.Move(ix, iy)
	}
}

func (in *Injector) Button(code uint16, down bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if down {
		in.btns[code] = true
	} else {
		if !in.btns[code] {
			return
		}
		delete(in.btns, code)
	}
	in.raw.Button(code, down)
}

func (in *Injector) Wheel(v, h int16) {
	in.mu.Lock()
	in.raw.Wheel(int32(v), int32(h))
	in.mu.Unlock()
}

// ReleaseAll releases every held key and button.
func (in *Injector) ReleaseAll() {
	in.mu.Lock()
	defer in.mu.Unlock()
	for k := range in.keys {
		sent := k
		if m, ok := in.mappedKy[k]; ok {
			sent = m
		}
		in.raw.Key(sent, 0)
	}
	for b := range in.btns {
		in.raw.Button(b, false)
	}
	clear(in.keys)
	clear(in.btns)
	clear(in.mappedKy)
}

func (in *Injector) Close() { in.ReleaseAll(); in.raw.Close() }
