//go:build linux

package main

import (
	"syscall"
	"unsafe"
)

func telemetryMonotonicMicros() (uint64, error) {
	var ts syscall.Timespec

	_, _, errno := syscall.Syscall(
		syscall.SYS_CLOCK_GETTIME,
		uintptr(1),
		uintptr(unsafe.Pointer(&ts)),
		0,
	)

	if errno != 0 {
		return 0, errno
	}

	return uint64(ts.Sec)*1000000 +
		uint64(ts.Nsec)/1000, nil
}
