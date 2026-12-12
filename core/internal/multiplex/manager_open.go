package multiplex

import (
	"context"
	"errors"
	"net"
)

// ManagedStream binds a stream to its owning engine.
// Stream IDs are local to each independent session.
type ManagedStream struct {
	sessionID uint64
	engine    *Engine
	stream    *Stream
}

func (s *ManagedStream) SessionID() uint64 {
	return s.sessionID
}

func (s *ManagedStream) StreamID() uint32 {
	return s.stream.ID()
}

func (s *ManagedStream) Done() <-chan struct{} {
	return s.stream.Done()
}

// Relay forwards a local TCP connection through
// the engine that owns this stream.
func (s *ManagedStream) Relay(local net.Conn) error {
	if local == nil {
		return errors.New("local connection required")
	}

	return s.engine.Relay(s.stream, local)
}

// Close abandons the stream and releases its capacity.
// It also notifies the remote endpoint asynchronously.
func (s *ManagedStream) Close() {
	if s.engine.session.Remove(s.stream.ID()) {
		if err := s.engine.router.queueReset(
			s.stream.ID(),
		); err != nil {
			s.engine.Close()
		}
	}
}

// Open reserves admission capacity before opening
// a stream on the selected engine.
//
// No manager lock is held during network operations.
func (m *SessionManager) Open(
	ctx context.Context,
	mapping string,
) (*ManagedStream, error) {
	if ctx == nil {
		return nil, errors.New("context required")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if !validMapping(mapping) {
		return nil, ErrInvalidMapping
	}

	reservation, err := m.Reserve()
	if err != nil {
		return nil, err
	}

	defer reservation.Release()

	engine := reservation.Engine()

	if engine.opener == nil {
		return nil, ErrSessionRole
	}

	stream, err := engine.opener.openWithAllocator(
		ctx,
		mapping,
		reservation.allocate,
	)
	if err != nil {
		return nil, err
	}

	managed := &ManagedStream{
		sessionID: reservation.ID(),
		engine:    engine,
		stream:    stream,
	}

	m.mu.Lock()

	closed := m.closed

	registered := m.sessions[reservation.ID()] == engine

	healthy := engineHealthy(engine)

	m.mu.Unlock()

	if closed {
		managed.Close()
		return nil, ErrManagerClosed
	}

	if !registered || !healthy {
		managed.Close()
		return nil, ErrSessionClosed
	}

	if err := ctx.Err(); err != nil {
		managed.Close()
		return nil, err
	}

	if stream.ctx.Err() != nil {
		managed.Close()
		return nil, ErrStreamClosed
	}

	return managed, nil
}
