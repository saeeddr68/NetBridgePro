//go:build windows

package multiplex

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	coreClockDLL       = syscall.NewLazyDLL("kernel32.dll")
	coreClockCounter   = coreClockDLL.NewProc("QueryPerformanceCounter")
	coreClockFrequency = coreClockDLL.NewProc("QueryPerformanceFrequency")
)

func coreClockFreq() int64 {
	var frequency int64

	result, _, _ := coreClockFrequency.Call(
		uintptr(unsafe.Pointer(&frequency)),
	)

	if result == 0 || frequency <= 0 {
		panic("QueryPerformanceFrequency failed")
	}

	return frequency
}

var coreClockHz = coreClockFreq()

func coreClockNow() int64 {
	var counter int64

	result, _, _ := coreClockCounter.Call(
		uintptr(unsafe.Pointer(&counter)),
	)

	if result == 0 {
		panic("QueryPerformanceCounter failed")
	}

	return counter
}

func coreClockElapsed(start int64) time.Duration {
	delta := coreClockNow() - start

	return time.Duration(
		float64(delta) * 1e9 / float64(coreClockHz),
	)
}
