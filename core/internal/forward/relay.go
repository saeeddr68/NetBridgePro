package forward

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"netbridgepro/internal/protocol"
)

const (
	BufferSize   = 32 * 1024
	WriteTimeout = 30 * time.Second
	ReadTimeout  = 5 * time.Minute
)

type halfConn interface {
	net.Conn
	CloseWrite() error
}

// Relay owns both connections until completion.
// Each tunnel carries exactly one TCP stream.
func Relay(
	ctx context.Context,
	local net.Conn,
	tunnel net.Conn,
	streamID uint32,
) error {
	if ctx == nil || local == nil ||
		tunnel == nil || streamID == 0 {
		return fmt.Errorf("invalid relay parameters")
	}

	defer local.Close()
	defer tunnel.Close()

	tcp, ok := local.(halfConn)
	if !ok {
		return fmt.Errorf("local connection lacks half-close")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	stop := context.AfterFunc(ctx, func() {
		local.Close()
		tunnel.Close()
	})
	defer stop()

	results := make(chan error, 2)

	go func() {
		results <- send(tcp, tunnel, streamID)
	}()

	go func() {
		results <- receive(tunnel, tcp, streamID)
	}()

	first := <-results

	if first != nil {
		local.Close()
		tunnel.Close()
	}

	second := <-results

	if err := ctx.Err(); err != nil {
		return err
	}

	if first != nil {
		return first
	}

	return second
}

func send(
	local net.Conn,
	tunnel net.Conn,
	streamID uint32,
) error {
	buf := make([]byte, BufferSize)

	for {
		if err := local.SetReadDeadline(
			time.Now().Add(ReadTimeout),
		); err != nil {
			return err
		}

		n, err := local.Read(buf)

		if n > 0 {
			if e := writeFrame(tunnel, protocol.Frame{
				Type:     protocol.TypeData,
				StreamID: streamID,
				Payload:  buf[:n],
			}); e != nil {
				return e
			}
		}

		if errors.Is(err, io.EOF) {
			return writeFrame(tunnel, protocol.Frame{
				Type:     protocol.TypeClose,
				StreamID: streamID,
			})
		}

		if err != nil {
			return err
		}

		if n == 0 {
			return io.ErrNoProgress
		}
	}
}

func receive(
	tunnel net.Conn,
	local halfConn,
	streamID uint32,
) error {
	for {
		if err := tunnel.SetReadDeadline(
			time.Now().Add(ReadTimeout),
		); err != nil {
			return err
		}

		frame, err := protocol.ReadFrame(tunnel)
		if err != nil {
			return err
		}

		if frame.StreamID != streamID {
			return fmt.Errorf("unexpected stream ID")
		}

		switch frame.Type {
		case protocol.TypeData:
			if len(frame.Payload) == 0 {
				return fmt.Errorf("empty data frame")
			}

			if err := local.SetWriteDeadline(
				time.Now().Add(WriteTimeout),
			); err != nil {
				return err
			}

			if err := writeAll(
				local, frame.Payload,
			); err != nil {
				return err
			}

		case protocol.TypeClose:
			if len(frame.Payload) != 0 {
				return fmt.Errorf("invalid close frame")
			}

			return local.CloseWrite()

		case protocol.TypeError:
			return fmt.Errorf("remote stream error")

		default:
			return fmt.Errorf("unexpected frame type")
		}
	}
}

func writeFrame(
	conn net.Conn,
	frame protocol.Frame,
) error {
	if err := conn.SetWriteDeadline(
		time.Now().Add(WriteTimeout),
	); err != nil {
		return err
	}

	return protocol.WriteFrame(conn, frame)
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)

		if err != nil {
			return err
		}

		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}

		data = data[n:]
	}

	return nil
}
