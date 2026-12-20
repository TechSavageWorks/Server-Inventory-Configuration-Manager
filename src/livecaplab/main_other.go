//go:build !windows

// Command livecaplab checks simmcap.sys on a disposable lab VM (Windows only).
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "livecaplab runs on Windows lab VMs only")
	os.Exit(2)
}
