package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"netbridgepro/internal/telemetry"
)

type runtimeTestProvider struct{}

func (runtimeTestProvider) TelemetrySnapshot() telemetry.Snapshot {
	return telemetry.Snapshot{
		Schema:      telemetry.SchemaVersion,
		InstanceID:  "runtime-test",
		CapturedAt:  time.Now().UTC(),
		CoreVersion: version,
		Role:        "server",
		Transport:   "tcp-tls",
		Mode:        "mux",
		State:       "starting",
	}
}

func TestRuntimeTelemetryLifecycle(t *testing.T) {
	var out, errOut bytes.Buffer

	started := false
	stopped := false

	provider := runtimeTestProvider{}

	stop := activateTelemetry(
		context.Background(),
		"/test/core.sock",
		provider,
		nil,
		func(
			ctx context.Context,
			path string,
			p telemetry.Provider,
		) (func(), error) {
			started = true

			if path != "/test/core.sock" {
				t.Fatal("incorrect socket path")
			}

			if err := p.TelemetrySnapshot().Validate(); err != nil {
				t.Fatal(err)
			}

			return func() {
				stopped = true
			}, nil
		},
		&out,
		&errOut,
	)

	if !started || stopped {
		t.Fatal("incorrect startup lifecycle")
	}

	if errOut.Len() != 0 ||
		!strings.Contains(
			out.String(),
			"Telemetry IPC active",
		) {
		t.Fatal("incorrect activation output")
	}

	stop()

	if !stopped {
		t.Fatal("telemetry shutdown missing")
	}
}

func TestRuntimeTelemetryFailureIsolation(t *testing.T) {
	var out, errOut bytes.Buffer

	stop := activateTelemetry(
		context.Background(),
		"/test/core.sock",
		runtimeTestProvider{},
		nil,
		func(
			context.Context,
			string,
			telemetry.Provider,
		) (func(), error) {
			return nil, errors.New("socket unavailable")
		},
		&out,
		&errOut,
	)

	if stop == nil {
		t.Fatal("missing safe cleanup function")
	}

	stop()

	if out.Len() != 0 {
		t.Fatal("failed activation reported success")
	}

	if !strings.Contains(
		errOut.String(),
		"Telemetry unavailable",
	) {
		t.Fatal("missing telemetry warning")
	}
}

func TestRuntimeTelemetryProviderFailure(t *testing.T) {
	var out, errOut bytes.Buffer

	stop := activateTelemetry(
		context.Background(),
		"/test/core.sock",
		nil,
		errors.New("provider initialization failed"),
		func(
			context.Context,
			string,
			telemetry.Provider,
		) (func(), error) {
			t.Fatal("invalid provider reached IPC")
			return nil, nil
		},
		&out,
		&errOut,
	)

	stop()

	if !strings.Contains(
		errOut.String(),
		"provider initialization failed",
	) {
		t.Fatal("provider failure lost")
	}
}

func TestRuntimeTelemetryExplicitActivation(t *testing.T) {
	ctx := context.Background()

	if runtimeTelemetryEnabled(ctx) {
		t.Fatal("unexpected telemetry activation")
	}

	enabled := context.WithValue(
		ctx,
		runtimeTelemetryContextKey{},
		true,
	)

	if !runtimeTelemetryEnabled(enabled) {
		t.Fatal("explicit activation ignored")
	}
}
