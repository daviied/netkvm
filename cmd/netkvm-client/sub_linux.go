//go:build linux

package main

import (
	"fmt"
	"os"

	"github.com/daviied/netkvm/internal/client"
)

// subcommand handles privileged helpers run via sudo (see packaging sudoers rule).
func subcommand(args []string) bool {
	switch args[0] {
	case "usbip-attach":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: usbip-attach <host> <busid>")
			os.Exit(2)
		}
		port, err := client.VHCIAttach(args[1], args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(port)
		return true
	case "usbip-detach":
		if len(args) != 2 {
			os.Exit(2)
		}
		if err := client.VHCIDetach(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return true
	}
	return false
}
