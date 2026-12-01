package proto

import (
	"bytes"
	"testing"
)

func TestUDPPackets(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	a, _ := NewAEAD(key)
	m := Motion{X: -5, Y: 1 << 40, WV: 120, WH: -240}
	p := SealMotion(a, 42, m)
	seq, got, err := OpenMotion(a, p)
	if err != nil || seq != 42 || got != m {
		t.Fatal(seq, got, err)
	}
	p[len(p)-1] ^= 1
	if _, _, err := OpenMotion(a, p); err == nil {
		t.Fatal("tampered packet accepted")
	}
	ping := SealPing(a, 99, 3)
	if s, ok := PingSession(ping); !ok || s != 99 {
		t.Fatal("session")
	}
	if seq, err := OpenPing(a, ping); err != nil || seq != 3 {
		t.Fatal(seq, err)
	}
	other, _ := NewAEAD(bytes.Repeat([]byte{8}, 32))
	if _, err := OpenPing(other, ping); err == nil {
		t.Fatal("wrong key accepted")
	}
	s, sm, ok := ParseSync(SyncFrame(7, m)[3:])
	if !ok || s != 7 || sm != m {
		t.Fatal("sync")
	}
}
