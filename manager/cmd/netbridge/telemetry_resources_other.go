//go:build !linux

package main

import "errors"

func telemetryMonotonicMicros() (uint64, error) {
	return 0, errors.New("monotonic systemd clock unavailable")
}
