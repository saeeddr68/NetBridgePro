package main

import (
	"strings"
	"testing"
	"time"
)

func TestReleaseProcessHealth(t *testing.T) {
	expected := strings.Repeat("a", 64)

	healthy := releaseProcessSample{
		ActiveState:   "active",
		SubState:      "running",
		PID:           123,
		Restarts:      0,
		DiskSHA256:    expected,
		ProcessSHA256: expected,
	}

	tests := []struct {
		name      string
		change    func(*releaseProcessSample, int)
		wantError bool
	}{
		{"healthy", func(s *releaseProcessSample, n int) {}, false},
		{"old-process", func(s *releaseProcessSample, n int) {
			s.ProcessSHA256 = strings.Repeat("b", 64)
		}, true},
		{"wrong-disk", func(s *releaseProcessSample, n int) {
			s.DiskSHA256 = strings.Repeat("b", 64)
		}, true},
		{"pid-change", func(s *releaseProcessSample, n int) {
			s.PID += n
		}, true},
		{"restart", func(s *releaseProcessSample, n int) {
			s.Restarts += n
		}, true},
		{"inactive", func(s *releaseProcessSample, n int) {
			s.ActiveState = "inactive"
		}, true},
		{"invalid-pid", func(s *releaseProcessSample, n int) {
			s.PID = 0
		}, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			count := 0

			err := verifyReleaseProcessHealth(
				expected,
				5,
				func() (releaseProcessSample, error) {
					count++
					sample := healthy
					test.change(&sample, count)
					return sample, nil
				},
				func(time.Duration) {},
			)

			if (err != nil) != test.wantError {
				t.Fatalf("unexpected result: %v", err)
			}

			if !test.wantError && count != 5 {
				t.Fatal("incomplete health verification")
			}
		})
	}
}
