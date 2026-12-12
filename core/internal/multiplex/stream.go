package multiplex

import (
	"context"
	"errors"
	"sync"
)

var (
	ErrStreamClosed = errors.New("stream closed")
	ErrStreamState  = errors.New("invalid stream state")
)

type StreamState uint8

const (
	StreamOpening StreamState = iota
	StreamOpen
	StreamHalfClosedLocal
	StreamHalfClosedRemote
	StreamClosed
	StreamReset
)

type Stream struct {
	id    uint32
	mu    sync.Mutex
	state StreamState

	sendWindow *FlowWindow
	recvWindow *FlowWindow
	buffer     *StreamBuffer

	ctx    context.Context
	cancel context.CancelFunc
}

func NewStream(
	parent context.Context,
	id uint32,
) (*Stream, error) {
	if parent == nil || id == 0 {
		return nil, ErrInvalidStream
	}

	if err := parent.Err(); err != nil {
		return nil, err
	}

	send, err := NewFlowWindow(InitialStreamWindow)
	if err != nil {
		return nil, err
	}

	recv, err := NewFlowWindow(InitialStreamWindow)
	if err != nil {
		return nil, err
	}

	buffer, err := NewStreamBuffer(InitialStreamWindow)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parent)

	return &Stream{
		id:         id,
		state:      StreamOpening,
		sendWindow: send,
		recvWindow: recv,
		buffer:     buffer,
		ctx:        ctx,
		cancel:     cancel,
	}, nil
}

func (s *Stream) ID() uint32 {
	return s.id
}

func (s *Stream) State() StreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Stream) Activate() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state != StreamOpening {
		return ErrStreamState
	}

	if err := s.ctx.Err(); err != nil {
		return err
	}

	s.state = StreamOpen
	return nil
}

func (s *Stream) CloseLocal() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch s.state {
	case StreamOpen:
		s.state = StreamHalfClosedLocal

	case StreamHalfClosedRemote:
		s.state = StreamClosed

	default:
		return ErrStreamState
	}

	s.sendWindow.Close()
	return nil
}

func (s *Stream) CloseRemote() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch s.state {
	case StreamOpen:
		s.state = StreamHalfClosedRemote

	case StreamHalfClosedLocal:
		s.state = StreamClosed

	default:
		return ErrStreamState
	}

	s.buffer.Finish()
	return nil
}

func (s *Stream) Done() <-chan struct{} {
	return s.ctx.Done()
}

func (s *Stream) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.state = StreamReset
	s.cancel()
	s.sendWindow.Close()
	s.recvWindow.Close()
	s.buffer.Close()
}

func (s *Stream) Dispose() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state != StreamClosed {
		s.state = StreamReset
	}

	s.cancel()
	s.sendWindow.Close()
	s.recvWindow.Close()
	s.buffer.Close()
}
