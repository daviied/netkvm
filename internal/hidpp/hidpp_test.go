package hidpp

import (
	"bytes"
	"testing"
)

// fake is a device with a fixed feature table and canned replies.
type fake struct {
	feats   map[uint16]byte
	replies map[[2]byte][]byte // (featIdx, fn) -> reply
	sent    [][]byte           // featIdx, fn, params...
}

func (f *fake) Request(dev, feat, fn byte, p ...byte) ([]byte, error) {
	f.sent = append(f.sent, append([]byte{feat, fn}, p...))
	out := make([]byte, 16)
	if feat == 0 && fn == 0 {
		out[0] = f.feats[uint16(p[0])<<8|uint16(p[1])]
		return out, nil
	}
	if feat == 0 && fn == 1 {
		out[0] = 4
		return out, nil
	}
	if r, ok := f.replies[[2]byte{feat, fn}]; ok {
		copy(out, r)
		return out, nil
	}
	return nil, Error{Code: 7}
}

func TestDPIRange(t *testing.T) {
	f := &fake{feats: map[uint16]byte{FDPI: 5}, replies: map[[2]byte][]byte{
		{5, 2}: {0, 0x03, 0xE8, 0x03, 0xE8},
		{5, 1}: {0, 0x00, 0xC8, 0xE0, 0x32, 0x01, 0x90, 0, 0}, // 200..400 step 50
	}}
	d := NewDevice(f, 1)
	info, err := d.DPI()
	if err != nil {
		t.Fatal(err)
	}
	want := []int{200, 250, 300, 350, 400}
	if info.Current != 1000 || len(info.Choices) != len(want) {
		t.Fatalf("%+v", info)
	}
	for i, v := range want {
		if info.Choices[i] != v {
			t.Fatalf("choices %v", info.Choices)
		}
	}
}

func TestBacklightWrite(t *testing.T) {
	f := &fake{feats: map[uint16]byte{FBacklight2: 9}, replies: map[[2]byte][]byte{
		{9, 0}: {1, 0x08, 0x28, 0, 0, 2, 0x2C, 0x01, 0x2C, 0x01, 0x2C, 0x01},
		{9, 2}: {8},
		{9, 1}: {},
	}}
	d := NewDevice(f, 1)
	b, err := d.Backlight()
	if err != nil || b.Mode != 1 || b.Levels != 8 || b.Level != 2 {
		t.Fatalf("%+v %v", b, err)
	}
	if err := d.SetBacklight(3, 5); err != nil {
		t.Fatal(err)
	}
	last := f.sent[len(f.sent)-1]
	want := []byte{9, 1, 1, 0x18, 0xFF, 5, 0x2C, 0x01, 0x2C, 0x01, 0x2C, 0x01}
	if !bytes.Equal(last, want) {
		t.Fatalf("sent % x", last)
	}
	d.SetBacklight(0xFF, 0)
	if last := f.sent[len(f.sent)-1]; last[2] != 0 {
		t.Fatalf("off sent % x", last)
	}
}

func TestDivertFlags(t *testing.T) {
	f := &fake{feats: map[uint16]byte{FReprog: 7}, replies: map[[2]byte][]byte{{7, 3}: {}}}
	d := NewDevice(f, 1)
	d.SetDivert(0x00C3, true, true)
	if last := f.sent[len(f.sent)-1]; !bytes.Equal(last, []byte{7, 3, 0x00, 0xC3, 0x33, 0, 0}) {
		t.Fatalf("% x", last)
	}
	d.SetDivert(0x0053, false, false)
	if last := f.sent[len(f.sent)-1]; last[4] != 0x22 {
		t.Fatalf("% x", last)
	}
}

func TestAsleep(t *testing.T) {
	if !Asleep(Error{Code: ErrV1ConnectFail, V1: true}) || Asleep(Error{Code: 4}) {
		t.Fatal("Asleep")
	}
}
