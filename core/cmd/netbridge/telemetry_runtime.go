package main

import (
	"context"
	"fmt"
	"io"
	"runtime"

	"netbridgepro/internal/telemetry"
	"netbridgepro/internal/telemetryipc"
)

type telemetryStarter func(
	context.Context,
	string,
	telemetry.Provider,
) (func(), error)

// Telemetry is optional observability infrastructure.
// Its startup failure must not stop the data plane.
func activateTelemetry(
	ctx context.Context,
	path string,
	provider telemetry.Provider,
	providerErr error,
	start telemetryStarter,
	out, errOut io.Writer,
) func() {
	noop := func() {}

	if providerErr != nil {
		fmt.Fprintln(
			errOut,
			"Telemetry unavailable:", providerErr,
		)
		return noop
	}

	if provider == nil || start == nil {
		fmt.Fprintln(
			errOut,
			"Telemetry unavailable: missing provider",
		)
		return noop
	}

	stop, err := start(ctx, path, provider)

	if err != nil {
		fmt.Fprintln(
			errOut,
			"Telemetry unavailable:", err,
		)
		return noop
	}

	if stop == nil {
		fmt.Fprintln(
			errOut,
			"Telemetry unavailable: invalid lifecycle",
		)
		return noop
	}

	fmt.Fprintln(out, "Telemetry IPC active")

	return stop
}

func startRuntimeTelemetry(
	ctx context.Context,
	provider telemetry.Provider,
	providerErr error,
	out, errOut io.Writer,
) func() {
	if runtime.GOOS != "linux" {
		return func() {}
	}

	return activateTelemetry(
		ctx,
		telemetryipc.SocketPath,
		provider,
		providerErr,
		telemetryipc.Start,
		out,
		errOut,
	)
}
