package multiplex

import (
	"context"
	"errors"
	"sync"

	"netbridgepro/internal/protocol"
)

var (
	ErrSessionClosed = errors.New("mux session closed")
	ErrUnknownStream = errors.New("unknown stream")
	ErrSessionRole   = errors.New("invalid session role")
)

type Session struct {
	mu        sync.Mutex
	registry  *StreamRegistry
	streams   map[uint32]*Stream
	initiator bool
	closed    bool

	ctx    context.Context
	cancel context.CancelFunc
}

func NewSession(
	parent context.Context,
	limit int,
	initiator bool,
) (*Session, error) {
	if parent == nil {
		return nil, errors.New("context required")
	}

	if err := parent.Err(); err != nil {
		return nil, err
	}

	registry, err := NewStreamRegistry(limit)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parent)

	s := &Session{
		registry:  registry,
		streams:   make(map[uint32]*Stream),
		initiator: initiator,
		ctx:       ctx,
		cancel:    cancel,
	}

	context.AfterFunc(ctx, s.Close)

	return s, nil
}

func (s *Session) Allocate() (*Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.ctx.Err() != nil {
		return nil, ErrSessionClosed
	}

	if !s.initiator {
		return nil, ErrSessionRole
	}

	id, err := s.registry.Allocate()
	if err != nil {
		return nil, err
	}

	stream, err := NewStream(s.ctx, id)
	if err != nil {
		s.registry.Remove(id)
		return nil, err
	}

	s.streams[id] = stream

	return stream, nil
}

func (s *Session) Register(id uint32) (*Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.ctx.Err() != nil {
		return nil, ErrSessionClosed
	}

	if s.initiator {
		return nil, ErrSessionRole
	}

	if err := s.registry.Register(id); err != nil {
		return nil, err
	}

	stream, err := NewStream(s.ctx, id)
	if err != nil {
		s.registry.Remove(id)
		return nil, err
	}

	s.streams[id] = stream

	return stream, nil
}

func (s *Session) Lookup(id uint32) (*Stream, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stream, ok := s.streams[id]
	return stream, ok
}

func (s *Session) Dispatch(f protocol.Frame) error {
	stream, ok := s.Lookup(f.StreamID)
	if !ok {
		return ErrUnknownStream
	}

	return stream.Dispatch(f)
}

func (s *Session) Remove(id uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	stream, ok := s.streams[id]
	if !ok {
		return false
	}

	stream.Dispose()
	delete(s.streams, id)
	s.registry.Remove(id)

	return true
}

func (s *Session) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.streams)
}

func (s *Session) Available() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.ctx.Err() != nil {
		return 0
	}

	return s.registry.Available()
}

func (s *Session) Done() <-chan struct{} {
	return s.ctx.Done()
}

func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}

	s.closed = true
	s.cancel()

	for id, stream := range s.streams {
		stream.Dispose()
		delete(s.streams, id)
	}

	s.registry.Close()
}
