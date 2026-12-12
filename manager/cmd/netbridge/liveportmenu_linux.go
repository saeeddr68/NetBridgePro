package main

import (
	"context"
	"path/filepath"
	"time"
)

func nativeLivePortMenuCall(
	req controlIPCRequest,
) (controlIPCResponse, error) {
	timeout := 10 * time.Second

	if req.Action == "ports-change" {
		timeout = 5 * time.Minute
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), timeout,
	)
	defer cancel()

	return controlIPCQuery(
		ctx,
		filepath.Join(controlIPCDir, "control.sock"),
		req,
	)
}
