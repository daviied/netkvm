package client

import "testing"

func TestPowerTracker(t *testing.T) {
	var got []string
	p := &powerTracker{onChange: func(s string) { got = append(got, s) }}
	p.ScreenOff(true)
	p.ScreenOff(true) // no change, no event
	p.Sleep(true)
	p.Sleep(false) // resume also clears screen off
	p.ScreenOff(false)
	want := []string{PowerScreenOff, PowerSleep, PowerActive}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v", got)
		}
	}
}
