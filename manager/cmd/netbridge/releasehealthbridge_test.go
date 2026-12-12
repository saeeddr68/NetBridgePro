package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReleaseHealthBridgeLifecycle(t *testing.T) {
	previousData := []byte("previous executable")
	candidateData := []byte("candidate executable")

	previous := releaseDataDigest(previousData)
	candidate := releaseDataDigest(candidateData)

	path := filepath.Join(t.TempDir(), "active.bin")

	if err := os.WriteFile(
		path, previousData, 0700,
	); err != nil {
		t.Fatal(err)
	}

	running := previous
	pid := 100
	validationRejected := false

	backend := releaseApplyBackend{
		Replace: func(
			path string,
			expected string,
			data []byte,
		) error {
			current, err := os.ReadFile(path)

			if err != nil {
				return err
			}

			if releaseDataDigest(current) != expected {
				return fmt.Errorf("stale executable")
			}

			return os.WriteFile(path, data, 0700)
		},

		Validate: func(string) error {
			if validationRejected {
				return fmt.Errorf("validation rejected")
			}

			return nil
		},

		Activate: func() error {
			data, err := os.ReadFile(path)

			if err != nil {
				return err
			}

			running = releaseDataDigest(data)
			pid++

			return nil
		},

		Health: func() error {
			return nil
		},
	}

	bound, err := bindReleaseProcessHealth(
		backend,
		previous,
		candidate,
		func() (releaseProcessSample, error) {
			data, err := os.ReadFile(path)

			if err != nil {
				return releaseProcessSample{}, err
			}

			return releaseProcessSample{
				ActiveState:   "active",
				SubState:      "running",
				PID:           pid,
				Restarts:      0,
				DiskSHA256:    releaseDataDigest(data),
				ProcessSHA256: running,
			}, nil
		},
		func(time.Duration) {},
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := bound.Health(); err != nil {
		t.Fatal(err)
	}

	t.Log("Previous executable health: PASS")

	if err := bound.Replace(
		path, previous, candidateData,
	); err != nil {
		t.Fatal(err)
	}

	if err := bound.Validate(path); err != nil {
		t.Fatal(err)
	}

	if err := bound.Health(); err == nil {
		t.Fatal("old running process accepted")
	}

	t.Log("Old running process rejection: PASS")

	if err := bound.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := bound.Health(); err != nil {
		t.Fatal(err)
	}

	t.Log("Candidate executable health: PASS")

	if err := bound.Replace(
		path, candidate, previousData,
	); err != nil {
		t.Fatal(err)
	}

	if err := bound.Validate(path); err != nil {
		t.Fatal(err)
	}

	if err := bound.Health(); err == nil {
		t.Fatal("stale candidate process accepted")
	}

	if err := bound.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := bound.Health(); err != nil {
		t.Fatal(err)
	}

	t.Log("Rollback executable health: PASS")

	if err := os.WriteFile(
		path, []byte("unknown executable"), 0700,
	); err != nil {
		t.Fatal(err)
	}

	if err := bound.Validate(path); err == nil {
		t.Fatal("unknown executable accepted")
	}

	t.Log("Unknown executable rejection: PASS")

	if err := os.WriteFile(
		path, candidateData, 0700,
	); err != nil {
		t.Fatal(err)
	}

	validationRejected = true

	if err := bound.Validate(path); err == nil {
		t.Fatal("failed validation accepted")
	}

	if err := bound.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := bound.Health(); err == nil {
		t.Fatal("failed validation changed expected identity")
	}

	t.Log("Failed validation identity protection: PASS")
}
