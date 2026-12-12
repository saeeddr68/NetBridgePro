package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"netbridgepro/internal/client"
	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/server"
	"netbridgepro/internal/telemetry"
)

type runtimeTelemetryContextKey struct{}

func runtimeTelemetryEnabled(ctx context.Context) bool {
	enabled, _ := ctx.Value(
		runtimeTelemetryContextKey{},
	).(bool)

	return enabled
}

func runMVP(
	ctx context.Context,
	command string,
	args []string,
	out, errOut io.Writer,
) int {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(errOut)

	path := fs.String("config", "", "Path to MVP JSON configuration")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *path == "" || fs.NArg() != 0 {
		fmt.Fprintf(
			errOut,
			"Usage: netbridge %s --config <file>\n",
			command,
		)
		return 2
	}

	cfg, err := mvpconfig.Load(*path)
	if err != nil {
		fmt.Fprintln(errOut, "Configuration error:", err)
		return 1
	}

	if command == "validate-mvp" {
		fmt.Fprintln(out, "MVP configuration valid")
		fmt.Fprintln(out, "Role:", cfg.Role)
		fmt.Fprintln(out, "Transport:", cfg.Transport)
		fmt.Fprintln(out, "Mode:", cfg.EffectiveMode())
		fmt.Fprintln(out, "Mappings:", len(cfg.Mappings))
		return 0
	}

	if cfg.Role != command {
		fmt.Fprintln(errOut, "Configuration role mismatch")
		return 1
	}

	if cfg.EffectiveMode() == mvpconfig.ModeMux {
		switch command {
		case "server":
			runtime, err := server.NewMux(cfg)
			if err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}

			if runtimeTelemetryEnabled(ctx) {
				provider, providerErr :=
					telemetry.NewMuxServerAdapter(
						runtime,
						version,
						cfg.Transport,
						uint64(len(cfg.Mappings)),
					)

				stopTelemetry := startRuntimeTelemetry(
					ctx,
					provider,
					providerErr,
					out,
					errOut,
				)

				defer stopTelemetry()
			}

			fmt.Fprintln(out, "Starting MUX server")

			if err := runtime.Run(ctx); err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}

			fmt.Fprintln(out, "MUX server stopped")
			return 0

		case "client":
			runtime, err := client.NewMux(cfg)
			if err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}

			if runtimeTelemetryEnabled(ctx) {
				provider, providerErr :=
					telemetry.NewMuxClientAdapter(
						runtime,
						version,
						cfg.Transport,
						uint64(len(cfg.Mappings)),
					)

				stopTelemetry := startRuntimeTelemetry(
					ctx,
					provider,
					providerErr,
					out,
					errOut,
				)

				defer stopTelemetry()
			}

			fmt.Fprintln(out, "Starting MUX client")

			if err := runtime.Run(ctx); err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}

			fmt.Fprintln(out, "MUX client stopped")
			return 0

		default:
			fmt.Fprintln(errOut, "Unsupported MUX command")
			return 1
		}
	}

	switch command {
	case "server":
		runtime, err := server.New(cfg)
		if err != nil {
			fmt.Fprintln(errOut, "Server initialization:", err)
			return 1
		}

		fmt.Fprintln(out, "Starting NetBridge server:", cfg.Listen)

		if err := runtime.Run(ctx); err != nil {
			fmt.Fprintln(errOut, "Server error:", err)
			return 1
		}

	case "client":
		runtime, err := client.New(cfg)
		if err != nil {
			fmt.Fprintln(errOut, "Client initialization:", err)
			return 1
		}

		fmt.Fprintln(out, "Starting NetBridge client:", cfg.NodeID)
		fmt.Fprintln(out, "Remote:", cfg.Remote)

		if err := runtime.RunForwarding(ctx); err != nil {
			fmt.Fprintln(errOut, "Client error:", err)
			return 1
		}

	default:
		fmt.Fprintln(errOut, "Unknown MVP command")
		return 2
	}

	fmt.Fprintln(out, "NetBridge stopped")
	return 0
}

func runRuntimeCommand(
	command string,
	args []string,
	out, errOut io.Writer,
) int {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	ctx = context.WithValue(
		ctx,
		runtimeTelemetryContextKey{},
		true,
	)

	return runMVP(ctx, command, args, out, errOut)
}
