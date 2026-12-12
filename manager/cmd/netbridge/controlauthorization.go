package main

import (
	"context"
	"errors"
)

func controlAuthorizeRemote(
	role string,
	next controlTransportHandler,
) controlTransportHandler {
	return func(
		ctx context.Context,
		req controlTransportRequest,
	) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		if next == nil {
			return errors.New("control handler unavailable")
		}

		if err := controlTransportValidate(req); err != nil {
			return err
		}

		switch role {
		case "Server":
			switch req.Action {
			case "prepare", "apply", "verify",
				"commit", "rollback", "status":
				return next(ctx, req)
			}

		case "Client":
			if req.Action == "status" {
				return next(ctx, req)
			}
		}

		return errors.New("remote action not authorized")
	}
}
