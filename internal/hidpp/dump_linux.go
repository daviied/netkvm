//go:build linux

package hidpp

import (
	"fmt"
	"io"
)

// Dump prints every HID++ device found and its features (for debugging).
func Dump(w io.Writer) {
	for _, n := range FindNodes() {
		fmt.Fprintf(w, "%s  usb %s  %s  receiver=%v\n", n.Path, n.BusID, n.Name, n.Receiver)
		t, err := OpenHidraw(n.Path)
		if err != nil {
			fmt.Fprintf(w, "  open: %v\n", err)
			continue
		}
		idxs := []byte{0xFF}
		if n.Receiver {
			idxs = []byte{1, 2, 3, 4, 5, 6}
		}
		for _, i := range idxs {
			d := NewDevice(t, i)
			if err := d.Ping(); err != nil {
				fmt.Fprintf(w, "  [%d] %v\n", i, err)
				continue
			}
			name, _ := d.Name()
			fmt.Fprintf(w, "  [%d] %s (%s) fw %s\n", i, name, d.Kind(), d.Firmware())
			if r, err := d.Call(FFeatureSet, 0); err == nil {
				for fi := 1; fi <= int(r[0]); fi++ {
					f, err := d.Call(FFeatureSet, 1, byte(fi))
					if err != nil {
						break
					}
					fmt.Fprintf(w, "    feature %#02x = %04X v%d\n", fi, uint16(f[0])<<8|uint16(f[1]), f[3])
				}
			}
			if b, err := d.Battery(); err == nil {
				fmt.Fprintf(w, "    battery %+v\n", *b)
			}
			if v, err := d.DPI(); err == nil {
				fmt.Fprintf(w, "    dpi %+v\n", *v)
			}
			if v, err := d.SmartShift(); err == nil {
				fmt.Fprintf(w, "    smartshift %+v\n", *v)
			}
			if v, err := d.WheelInvert(); err == nil {
				fmt.Fprintf(w, "    wheel invert %v\n", v)
			}
			if v, err := d.ThumbInvert(); err == nil {
				fmt.Fprintf(w, "    thumb invert %v\n", v)
			}
			if v, err := d.Backlight(); err == nil {
				fmt.Fprintf(w, "    backlight %+v raw % x\n", *v, v.raw)
			}
			if v, err := d.FnSwap(); err == nil {
				fmt.Fprintf(w, "    fn swap %v\n", v)
			}
			if cs, err := d.Controls(); err == nil {
				for _, c := range cs {
					fmt.Fprintf(w, "    control %04X %s divertable=%v rawxy=%v\n", c.CID, c.Name, c.Divertable, c.RawXY)
				}
			}
		}
		t.Close()
	}
}
