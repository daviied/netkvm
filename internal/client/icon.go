package client

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"runtime"
)

// TrayIcon draws the tray icon (blue rounded square with a keyboard).
// connected=false draws it grey.
func TrayIcon(connected bool) []byte {
	const n = 64
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	bg := color.NRGBA{0x1f, 0x6f, 0xeb, 0xff}
	if !connected {
		bg = color.NRGBA{0x6e, 0x76, 0x81, 0xff}
	}
	white := color.NRGBA{0xff, 0xff, 0xff, 0xff}
	r := 12
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := 0, 0
			if x < r {
				dx = r - x
			} else if x >= n-r {
				dx = x - (n - r - 1)
			}
			if y < r {
				dy = r - y
			} else if y >= n-r {
				dy = y - (n - r - 1)
			}
			if dx*dx+dy*dy <= r*r {
				img.Set(x, y, bg)
			}
		}
	}
	rect := func(x0, y0, x1, y1 int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.Set(x, y, white)
			}
		}
	}
	// keyboard outline
	rect(10, 20, 54, 23)
	rect(10, 42, 54, 45)
	rect(10, 20, 13, 45)
	rect(51, 20, 54, 45)
	// keys
	for i := 0; i < 4; i++ {
		rect(17+i*9, 27, 23+i*9, 32)
	}
	rect(22, 35, 42, 39)
	var buf bytes.Buffer
	png.Encode(&buf, img)
	if runtime.GOOS != "windows" {
		return buf.Bytes()
	}
	// Windows wants ICO: wrap the PNG.
	p := buf.Bytes()
	ico := []byte{0, 0, 1, 0, 1, 0, n, n, 0, 0, 1, 0, 32, 0}
	ico = binary.LittleEndian.AppendUint32(ico, uint32(len(p)))
	ico = binary.LittleEndian.AppendUint32(ico, 22)
	return append(ico, p...)
}
