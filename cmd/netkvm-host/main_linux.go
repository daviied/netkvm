//go:build linux

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/daviied/netkvm/internal/hidpp"
	"github.com/daviied/netkvm/internal/host"
)

var version = "dev"

func main() {
	dataDir := flag.String("data", "/var/lib/netkvm", "data directory (config, TLS cert)")
	showVer := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}
	if flag.Arg(0) == "hidpp-dump" {
		hidpp.Dump(os.Stdout)
		return
	}
	log.SetFlags(log.LstdFlags)
	if os.Geteuid() != 0 {
		log.Println("warning: not running as root; device grabbing and USB/IP export will fail")
	}
	cfgPath := filepath.Join(*dataDir, "config.json")
	cfg, err := host.LoadConfig(cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cert, fp, err := host.LoadOrCreateCert(*dataDir)
	if err != nil {
		log.Fatalf("tls cert: %v", err)
	}
	log.Printf("NetKVM host %s, TLS fingerprint %s", version, fp)
	h := host.NewHub(cfg, cfgPath)
	h.Fingerprint = fp
	h.Version = version
	h.StartUpdater(version)
	h.StartLogitech()
	go func() { log.Fatal(h.ServeClients(fmt.Sprintf(":%d", cfg.ClientPort), cert)) }()
	go func() { log.Fatal(h.ServeUSBIP(":3240")) }()
	go func() { log.Fatal(h.ServeUDP(fmt.Sprintf(":%d", cfg.ClientPort))) }()
	go func() { log.Fatal(h.ServeWeb(fmt.Sprintf(":%d", cfg.WebPort))) }()
	h.Run()
}
