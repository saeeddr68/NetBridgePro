package multiplex

import (
	"context"
	"errors"
	"net"

	"netbridgepro/internal/protocol"
)

type FrameHandler func(protocol.Frame) error

// ReadFrames owns the read side of one transport.
// Only one reader may run per connection.
func ReadFrames(
	ctx context.Context,
	conn net.Conn,
	handler FrameHandler,
) error {
	return readFrames(ctx, conn, handler, false)
}

// readFramesReusable requires synchronous handlers that
// do not retain borrowed data payloads.
func readFramesReusable(
	ctx context.Context,
	conn net.Conn,
	handler FrameHandler,
) error {
	return readFrames(ctx, conn, handler, true)
}

func readFrames(
	ctx context.Context,
	conn net.Conn,
	handler FrameHandler,
	reuseData bool,
) error {
	if ctx == nil || conn == nil || handler == nil {
		return errors.New("invalid reader parameters")
	}

	defer conn.Close()

	stop := context.AfterFunc(ctx, func() {
		conn.Close()
	})
	defer stop()

	var decoder protocol.Decoder

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		var frame protocol.Frame
		var err error

		if reuseData {
			frame, err = decoder.Read(conn)
		} else {
			frame, err = protocol.ReadFrame(conn)
		}

		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}

		if err := handler(frame); err != nil {
			return err
		}
	}
}
