//go:build windows

package client

import (
	"testing"
	"time"
)

func TestWatchPowerStarts(t *testing.T) {
	p := &powerTracker{}
	errc := make(chan error, 1)
	go func() { errc <- watchPower(p) }()
	select {
	case err := <-errc:
		t.Fatalf("watchPower returned: %v", err)
	case <-time.After(1500 * time.Millisecond):
	}
	if p.Current() != PowerActive {
		t.Fatal(p.Current())
	}
}
