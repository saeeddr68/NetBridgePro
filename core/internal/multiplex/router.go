package multiplex

import (
	"errors"

	"netbridgepro/internal/protocol"
)

type Router struct {
	session   *Session
	writer    *FrameWriter
	opener    *Opener
	acceptor  *Acceptor
	resets    chan protocol.Frame
	heartbeat *Heartbeat
	pongs     chan protocol.Frame
}

func NewRouter(
	session *Session,
	writer *FrameWriter,
	opener *Opener,
	acceptor *Acceptor,
) (*Router, error) {
	if session == nil || writer == nil {
		return nil, errors.New("invalid router parameters")
	}

	if session.initiator {
		if opener == nil || acceptor != nil ||
			opener.session != session ||
			opener.writer != writer {
			return nil, ErrSessionRole
		}
	} else {
		if acceptor == nil || opener != nil ||
			acceptor.session != session ||
			acceptor.writer != writer {
			return nil, ErrSessionRole
		}
	}

	r := &Router{
		session:   session,
		writer:    writer,
		opener:    opener,
		acceptor:  acceptor,
		resets:    make(chan protocol.Frame, 128),
		heartbeat: NewHeartbeat(),
		pongs: make(
			chan protocol.Frame,
			MaxQueuedHeartbeatFrames,
		),
	}

	go r.resetLoop()
	go r.heartbeatReplyLoop()

	return r, nil
}

func (r *Router) resetLoop() {
	for {
		select {
		case <-r.session.Done():
			return

		case frame := <-r.resets:
			if err := r.writer.Write(frame); err != nil {
				r.session.Close()
				_ = r.writer.Close()
				return
			}
		}
	}
}

// Heartbeat replies must never block the reader.
func (r *Router) heartbeatReplyLoop() {
	for {
		select {
		case <-r.session.Done():
			return

		case pong := <-r.pongs:
			if err := r.writer.Write(pong); err != nil {
				r.session.Close()
				_ = r.writer.Close()
				return
			}
		}
	}
}

func (r *Router) handleHeartbeat(
	frame protocol.Frame,
) error {
	switch frame.Type {
	case protocol.TypePing:
		pong, err := HeartbeatReply(frame)
		if err != nil {
			return err
		}

		select {
		case <-r.session.Done():
			return ErrSessionClosed

		case r.pongs <- pong:
			return nil

		default:
			return ErrControlQueueFull
		}

	case protocol.TypePong:
		_, err := r.heartbeat.HandlePong(frame)
		return err

	default:
		return ErrInvalidMuxFrame
	}
}

func (r *Router) queueReset(id uint32) error {
	frame, err := ResetFrame(id)
	if err != nil {
		return err
	}

	select {
	case <-r.session.Done():
		return ErrSessionClosed

	case r.resets <- frame:
		return nil

	default:
		return ErrControlQueueFull
	}
}

// PreviouslyIssued uses bounded registry state.
// It does not retain a list of retired stream IDs.
func (s *Session) PreviouslyIssued(id uint32) bool {
	if id == 0 {
		return false
	}

	registry := s.registry

	registry.mu.Lock()
	defer registry.mu.Unlock()

	if s.initiator {
		return uint64(id) < registry.next
	}

	return id <= registry.remoteHighWater
}

func (r *Router) Handle(
	frame protocol.Frame,
) error {
	if err := frame.Validate(); err != nil {
		return err
	}

	if frame.StreamID == 0 {
		return r.handleHeartbeat(frame)
	}

	switch frame.Type {
	case protocol.TypeOpen,
		protocol.TypeData,
		protocol.TypeClose,
		protocol.TypeError,
		protocol.TypeWindowUpdate:

	default:
		return ErrInvalidMuxFrame
	}

	if r.opener != nil {
		handled, err := r.opener.Handle(frame)
		if err != nil {
			return err
		}

		if handled {
			return nil
		}
	}

	if r.acceptor != nil &&
		frame.Type == protocol.TypeOpen {
		_, err := r.acceptor.Handle(frame)
		return err
	}

	stream, ok := r.session.Lookup(frame.StreamID)

	if !ok {
		if r.session.PreviouslyIssued(frame.StreamID) {
			return nil
		}

		// A reset may refer to a rejected Open request.
		// Never answer a reset with another reset.
		if frame.Type == protocol.TypeError {
			return nil
		}

		return ErrUnknownStream
	}

	if frame.Type == protocol.TypeError {
		stream.Reset()
		r.session.Remove(stream.ID())
		return nil
	}

	if stream.State() == StreamReset {
		return nil
	}

	if err := stream.Dispatch(frame); err != nil {
		stream.Reset()
		r.session.Remove(stream.ID())

		return r.queueReset(stream.ID())
	}

	return nil
}
