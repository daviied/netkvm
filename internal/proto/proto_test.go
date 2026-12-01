package proto

import (
	"bytes"
	"testing"
)

func TestFrames(t *testing.T) {
	var b bytes.Buffer
	b.Write(KeyFrame(MsgKey, 300, 1))
	b.Write(PairFrame(MsgMove, -5, 1234))
	f, _ := JSONFrame(MsgRequest, Request{Action: "take"})
	b.Write(f)
	typ, p, err := ReadFrame(&b, nil)
	if err != nil || typ != MsgKey || U16(p) != 300 || p[2] != 1 {
		t.Fatal(typ, p, err)
	}
	typ, p, _ = ReadFrame(&b, nil)
	if typ != MsgMove || I16(p) != -5 || I16(p[2:]) != 1234 {
		t.Fatal(typ, p)
	}
	typ, p, _ = ReadFrame(&b, nil)
	if typ != MsgRequest || string(p) != `{"action":"take"}` {
		t.Fatal(typ, string(p))
	}
}
