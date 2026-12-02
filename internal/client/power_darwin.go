//go:build darwin

package client

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

extern void goPowerEvent(int kind);

static void startPowerObservers(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		NSNotificationCenter *nc = [[NSWorkspace sharedWorkspace] notificationCenter];
		NSOperationQueue *q = [NSOperationQueue mainQueue];
		[nc addObserverForName:NSWorkspaceWillSleepNotification object:nil queue:q usingBlock:^(NSNotification *n) { goPowerEvent(1); }];
		[nc addObserverForName:NSWorkspaceDidWakeNotification object:nil queue:q usingBlock:^(NSNotification *n) { goPowerEvent(2); }];
		[nc addObserverForName:NSWorkspaceScreensDidSleepNotification object:nil queue:q usingBlock:^(NSNotification *n) { goPowerEvent(3); }];
		[nc addObserverForName:NSWorkspaceScreensDidWakeNotification object:nil queue:q usingBlock:^(NSNotification *n) { goPowerEvent(4); }];
	});
}
*/
import "C"

var darwinPower *powerTracker

//export goPowerEvent
func goPowerEvent(kind C.int) {
	p := darwinPower
	if p == nil {
		return
	}
	switch kind {
	case 1:
		p.Sleep(true)
	case 2:
		p.Sleep(false)
	case 3:
		p.ScreenOff(true)
	case 4:
		p.ScreenOff(false)
	}
}

// watchPower uses NSWorkspace notifications (delivered on the main run loop,
// which the tray icon runs).
func watchPower(p *powerTracker) error {
	darwinPower = p
	C.startPowerObservers()
	return nil
}
