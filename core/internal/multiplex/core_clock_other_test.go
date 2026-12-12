//go:build !windows

package multiplex

import "time"

var coreClockOrigin = time.Now()

func coreClockNow() int64 {
	return time.Since(coreClockOrigin).Nanoseconds()
}

func coreClockElapsed(start int64) time.Duration {
	return time.Duration(coreClockNow() - start)
}
