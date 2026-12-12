//go:build !linux

package telemetryipc

import (
	"context"
	"errors"

	"netbridgepro/internal/telemetry"
)

func Start(
	ctx context.Context,
	path string,
	provider telemetry.Provider,
) (func(), error) {
	return nil, errors.New(
		"telemetry Unix IPC is available on Linux only",
	)
}
