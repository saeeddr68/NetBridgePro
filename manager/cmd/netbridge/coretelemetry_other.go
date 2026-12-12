//go:build !linux

package main

import "errors"

func queryCoreTelemetry(
	expectedPID int,
) (Snapshot, error) {
	return Snapshot{}, errors.New(
		"Linux telemetry IPC unavailable",
	)
}
