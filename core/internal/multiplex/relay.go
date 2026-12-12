package multiplex

import (
	"errors"
	"io"
	"net"
	"sync"

	"netbridgepro/internal/protocol"
)

type halfCloseWriter interface {
	CloseWrite() error
}

// RelayTCP owns the local connection until the stream ends.
func RelayTCP(
	session *Session,
	stream *Stream,
	writer *FrameWriter,
	local net.Conn,
) error {
	if session == nil || stream == nil ||
		writer == nil || local == nil {
		return errors.New("invalid relay parameters")
	}

	defer local.Close()

	registered, ok := session.Lookup(stream.ID())
	if !ok || registered != stream {
		return ErrUnknownStream
	}

	defer session.Remove(stream.ID())

	stop := contextAfterStream(stream, local)
	defer stop()

	results := make(chan error, 2)

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		results <- relayUpload(stream, writer, local)
	}()

	go func() {
		defer wg.Done()

		err := stream.DrainTo(writer, local)

		if err == nil {
			if half, ok := local.(halfCloseWriter); ok {
				err = half.CloseWrite()
			} else {
				err = errors.New("half-close unsupported")
			}
		}

		results <- err
	}()

	var firstErr error

	for i := 0; i < 2; i++ {
		err := <-results

		if err != nil && firstErr == nil {
			firstErr = err

			stream.Reset()
			local.Close()

			select {
			case <-session.Done():
			default:
				frame, _ := ResetFrame(stream.ID())

				if err := writer.Write(frame); err != nil {
					session.Close()
					writer.Close()
				}
			}
		}
	}

	wg.Wait()

	return firstErr
}

func contextAfterStream(
	stream *Stream,
	local net.Conn,
) func() {
	stop := make(chan struct{})
	finished := make(chan struct{})

	go func() {
		defer close(finished)

		select {
		case <-stream.Done():
			local.Close()

		case <-stop:
		}
	}()

	return func() {
		close(stop)
		<-finished
	}
}

func relayUpload(
	stream *Stream,
	writer *FrameWriter,
	local net.Conn,
) error {
	buf := make([]byte, MaxDataFrameSize)

	for {
		n, err := local.Read(buf)

		if n > 0 {
			if sendErr := stream.SendData(
				writer, buf[:n],
			); sendErr != nil {
				return sendErr
			}
		}

		if errors.Is(err, io.EOF) {
			if err := stream.CloseLocal(); err != nil {
				return err
			}

			return writer.Write(protocol.Frame{
				Type:     protocol.TypeClose,
				StreamID: stream.ID(),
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
