package multiplex

import (
	"encoding/binary"
	"errors"

	"netbridgepro/internal/protocol"
)

var (
	ErrInvalidMuxFrame = errors.New("invalid multiplex frame")
	ErrFlowViolation   = errors.New("stream flow control violation")
)

func (s *Stream) Dispatch(f protocol.Frame) error {
	if f.StreamID != s.id {
		return ErrInvalidMuxFrame
	}

	if err := f.Validate(); err != nil {
		return err
	}

	switch f.Type {
	case protocol.TypeData:
		return s.receiveData(f.Payload)

	case protocol.TypeWindowUpdate:
		if len(f.Payload) != 4 {
			return ErrInvalidMuxFrame
		}

		credit := binary.BigEndian.Uint32(f.Payload)

		if credit == 0 || credit > InitialStreamWindow {
			return ErrInvalidCredit
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		switch s.state {
		case StreamOpen, StreamHalfClosedRemote:
			return s.sendWindow.Release(credit)

		case StreamHalfClosedLocal, StreamClosed:
			return nil

		default:
			return ErrStreamState
		}

	case protocol.TypeClose:
		if len(f.Payload) != 0 {
			return ErrInvalidMuxFrame
		}

		return s.CloseRemote()

	case protocol.TypeError:
		s.Reset()
		return nil

	default:
		return ErrInvalidMuxFrame
	}
}

func (s *Stream) receiveData(data []byte) error {
	if len(data) == 0 || len(data) > MaxDataFrameSize {
		return ErrInvalidMuxFrame
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state != StreamOpen &&
		s.state != StreamHalfClosedLocal {
		return ErrStreamState
	}

	size := uint32(len(data))

	if !s.recvWindow.TryAcquire(size) {
		return ErrFlowViolation
	}

	if _, err := s.buffer.Write(data); err != nil {
		_ = s.recvWindow.Release(size)
		return err
	}

	return nil
}

func (s *Stream) ReturnCredit(size uint32) (
	protocol.Frame, error,
) {
	if err := s.recvWindow.Release(size); err != nil {
		return protocol.Frame{}, err
	}

	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, size)

	return protocol.Frame{
		Type:     protocol.TypeWindowUpdate,
		StreamID: s.id,
		Payload:  payload,
	}, nil
}
