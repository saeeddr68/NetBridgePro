package multiplex

import (
	"errors"
	"io"

	"netbridgepro/internal/protocol"
)

// SendData must have a single producer per stream.
func (s *Stream) SendData(
	writer *FrameWriter,
	data []byte,
) error {
	if writer == nil {
		return errors.New("writer required")
	}

	for len(data) > 0 {
		state := s.State()

		if state != StreamOpen &&
			state != StreamHalfClosedRemote {
			return ErrStreamState
		}

		size := min(len(data), MaxDataFrameSize)

		if err := s.sendWindow.Acquire(
			s.ctx, uint32(size),
		); err != nil {
			return err
		}

		if err := writer.Write(protocol.Frame{
			Type:     protocol.TypeData,
			StreamID: s.id,
			Payload:  data[:size],
		}); err != nil {
			s.Reset()
			return err
		}

		data = data[size:]
	}

	return nil
}

// DrainTo must have a single consumer per stream.
// Credit is returned only after successful delivery.
func (s *Stream) DrainTo(
	writer *FrameWriter,
	destination io.Writer,
) error {
	if writer == nil || destination == nil {
		return errors.New("invalid transfer parameters")
	}

	buf := make([]byte, MaxDataFrameSize)

	for {
		n, err := s.buffer.Read(s.ctx, buf)

		if n > 0 {
			pending := buf[:n]

			for len(pending) > 0 {
				written, writeErr := destination.Write(pending)

				if writeErr != nil {
					s.Reset()
					return writeErr
				}

				if written <= 0 ||
					written > len(pending) {
					s.Reset()
					return io.ErrShortWrite
				}

				pending = pending[written:]
			}

			frame, creditErr := s.ReturnCredit(uint32(n))
			if creditErr != nil {
				s.Reset()
				return creditErr
			}

			if creditErr := writer.Write(frame); creditErr != nil {
				s.Reset()
				return creditErr
			}
		}

		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}
	}
}
