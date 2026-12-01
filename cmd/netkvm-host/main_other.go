//go:build !linux

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Println("netkvm-host runs on Linux only (Ubuntu VM with USB passthrough).")
	os.Exit(1)
}
