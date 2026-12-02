package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"fyne.io/systray"
	"github.com/daviied/netkvm/internal/client"
)

var version = "dev"

// The tray (macOS AppKit, Windows message loop) must run on the main thread.
func init() { runtime.LockOSThread() }

func main() {
	if len(os.Args) > 1 && subcommand(os.Args[1:]) {
		return
	}
	headless := flag.Bool("headless", false, "run without tray icon")
	showVer := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}
	client.Version = version
	setupLog()

	cfg := client.LoadConfig()
	ln, err := client.ListenUI(*cfg)
	if err != nil {
		// Probably already running: just open its control panel.
		client.OpenBrowser(client.UIURL(*cfg))
		return
	}
	c := client.New(cfg)
	go func() { log.Fatal(c.ServeUI(ln)) }()
	go c.Run()
	c.StartUpdater()
	c.StartPowerWatch()
	if cfg.Host == "" {
		client.OpenBrowser(client.UIURL(*cfg))
	}
	if *headless {
		select {}
	}
	systray.Run(func() { onReady(c) }, nil)
}

func setupLog() {
	dir := client.ConfigDir()
	os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, "client.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 2<<20 {
		os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		log.SetOutput(io.MultiWriter(f, os.Stderr))
	}
}

func onReady(c *client.Client) {
	systray.SetIcon(client.TrayIcon(false))
	systray.SetTooltip("NetKVM")
	status := systray.AddMenuItem("Starting…", "")
	status.Disable()
	systray.AddSeparator()
	takeAll := systray.AddMenuItem("Take all devices", "Move every hotkey device to this computer")
	releaseAll := systray.AddMenuItem("Release my devices", "")
	open := systray.AddMenuItem("Open control panel", "")
	upd := systray.AddMenuItem("Check for updates", "")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit", "")

	update := func() {
		s := c.Snapshot()
		status.SetTitle(s.Status)
		systray.SetIcon(client.TrayIcon(s.Connected))
		systray.SetTooltip("NetKVM: " + s.Status)
		if u := c.UpdateStatus(); u.Installing {
			upd.SetTitle("Installing update...")
		} else if u.Available {
			upd.SetTitle("Install update " + u.Latest)
		} else {
			upd.SetTitle("Check for updates")
		}
	}
	c.OnChange = update
	update()
	go func() {
		for {
			select {
			case <-takeAll.ClickedCh:
				c.Request("take_all", "")
			case <-releaseAll.ClickedCh:
				c.Request("release_all", "")
			case <-upd.ClickedCh:
				if c.UpdateStatus().Available {
					go c.InstallUpdate()
				} else {
					go func() { c.CheckUpdate(); update() }()
				}
			case <-open.ClickedCh:
				client.OpenBrowser(client.UIURL(c.Config()))
			case <-quit.ClickedCh:
				systray.Quit()
				os.Exit(0)
			}
		}
	}()
}
