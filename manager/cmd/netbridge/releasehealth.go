package main

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

type releaseProcessSample struct {
	ActiveState   string
	SubState      string
	PID           int
	Restarts      int
	DiskSHA256    string
	ProcessSHA256 string
}

type releaseProcessReader func() (releaseProcessSample, error)

func verifyReleaseProcessHealth(
	expected string,
	samples int,
	read releaseProcessReader,
	wait func(time.Duration),
) error {
	digest, err := hex.DecodeString(expected)

	if err != nil || len(digest) != 32 ||
		expected != strings.ToLower(expected) {
		return fmt.Errorf("invalid expected executable digest")
	}

	if samples < 2 || samples > 20 ||
		read == nil || wait == nil {
		return fmt.Errorf("invalid health policy")
	}

	var first releaseProcessSample

	for i := 0; i < samples; i++ {
		current, err := read()

		if err != nil {
			return fmt.Errorf("health sample %d: %w", i+1, err)
		}

		if current.ActiveState != "active" ||
			current.SubState != "running" ||
			current.PID <= 1 ||
			current.Restarts < 0 {
			return fmt.Errorf("service is not healthy")
		}

		if current.DiskSHA256 != expected ||
			current.ProcessSHA256 != expected {
			return fmt.Errorf("executable identity mismatch")
		}

		if i == 0 {
			first = current
		} else if current.PID != first.PID ||
			current.Restarts != first.Restarts {
			return fmt.Errorf("unstable service process")
		}

		if i+1 < samples {
			wait(time.Second)
		}
	}

	return nil
}
