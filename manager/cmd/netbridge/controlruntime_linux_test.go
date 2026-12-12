package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func controlRuntimeTestOutput(
	pid int, restarts uint64,
) string {
	return fmt.Sprintf(
		"MainPID=%d\nNRestarts=%d\nActiveState=active\nSubState=running\n",
		pid, restarts,
	)
}

func TestControlNativeRuntimeSample(t *testing.T) {
	sample, err := controlRuntimeParseSample(
		controlRuntimeTestOutput(1234, 0),
	)

	if err != nil ||
		sample.PID != 1234 ||
		sample.Restarts != 0 {
		t.Fatal("valid service sample rejected", err)
	}
}

func TestControlNativeRuntimeInvalidSamples(t *testing.T) {
	for _, value := range []string{
		"MainPID=0\nNRestarts=0\nActiveState=active\nSubState=running",
		"MainPID=1234\nNRestarts=bad\nActiveState=active\nSubState=running",
		"MainPID=1234\nNRestarts=0\nActiveState=failed\nSubState=failed",
		"MainPID=1234\nMainPID=5678\nNRestarts=0\nActiveState=active\nSubState=running",
		"MainPID=1234\nActiveState=active\nSubState=running",
	} {
		if _, err := controlRuntimeParseSample(
			value,
		); err == nil {
			t.Fatal("invalid sample accepted", value)
		}
	}
}

func TestControlNativeRuntimeHealth(t *testing.T) {
	cases := []struct {
		name           string
		pidChange      bool
		restartChange  bool
		commandFailure bool
		wantError      bool
	}{
		{name: "stable"},
		{
			name:      "pid_changed",
			pidChange: true,
			wantError: true,
		},
		{
			name:          "restart_detected",
			restartChange: true,
			wantError:     true,
		},
		{
			name:           "command_failure",
			commandFailure: true,
			wantError:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0

			runtime := &controlNativeRuntime{
				systemctl: controlNativeSystemctl,
				unit:      controlNativeUnit,
				interval:  time.Millisecond,
				samples:   5,
				run: func(
					_ context.Context,
					name string, args ...string,
				) (string, error) {
					calls++

					if name != controlNativeSystemctl ||
						len(args) < 2 ||
						args[0] != "show" ||
						args[1] != controlNativeUnit {
						return "", errors.New("unexpected command")
					}

					pid := 1234
					restarts := uint64(0)

					if calls > 1 {
						if tc.pidChange {
							pid++
						}

						if tc.restartChange {
							restarts++
						}

						if tc.commandFailure {
							return "", errors.New("systemctl failed")
						}
					}

					return controlRuntimeTestOutput(
						pid, restarts,
					), nil
				},
			}

			err := runtime.Health(
				context.Background(),
			)

			if (err != nil) != tc.wantError {
				t.Fatal("unexpected health result", err)
			}

			if !tc.wantError && calls != 5 {
				t.Fatal("incorrect sample count")
			}
		})
	}
}

func TestControlNativeRuntimeCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	runtime := &controlNativeRuntime{
		systemctl: controlNativeSystemctl,
		unit:      controlNativeUnit,
		interval:  time.Second,
		samples:   5,
		run: func(
			context.Context, string, ...string,
		) (string, error) {
			cancel()

			return controlRuntimeTestOutput(
				1234, 0,
			), nil
		},
	}

	if err := runtime.Health(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation not propagated", err)
	}
}
