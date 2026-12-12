//go:build !linux

package main

import "os"

func runControlIPCCommand(_ []string) int {
	os.Stderr.WriteString("Control IPC requires Linux\n")
	return 2
}
