package multiplex

import (
	"context"
	"errors"
	"net"
	"sync"
)

type Engine struct {
	conn     net.Conn
	session  *Session
	writer   *FrameWriter
	router   *Router
	opener   *Opener
	acceptor *Acceptor

	done      chan struct{}
	closeOnce sync.Once

	mu  sync.Mutex
	err error
}

// NewEngine takes ownership of the transport once the
// frame writer is created, including later setup failures.
// Earlier validation failures leave ownership with the caller.
func NewEngine(
	parent context.Context,
	conn net.Conn,
	limit int,
	initiator bool,
	targets map[string]string,
) (*Engine, error) {
	if parent == nil || conn == nil {
		return nil, errors.New("invalid engine parameters")
	}

	if initiator && len(targets) != 0 {
		return nil, ErrSessionRole
	}

	session, err := NewSession(parent, limit, initiator)
	if err != nil {
		return nil, err
	}

	writer, err := NewFrameWriter(conn)
	if err != nil {
		session.Close()
		return nil, err
	}

	e := &Engine{
		conn:    conn,
		session: session,
		writer:  writer,
		done:    make(chan struct{}),
	}

	if initiator {
		e.opener, err = NewOpener(session, writer)
	} else {
		e.acceptor, err = NewAcceptor(
			session, writer, targets,
		)
	}

	if err != nil {
		session.Close()
		_ = writer.Close()
		return nil, err
	}

	e.router, err = NewRouter(
		session,
		writer,
		e.opener,
		e.acceptor,
	)

	if err != nil {
		session.Close()
		_ = writer.Close()
		return nil, err
	}

	go e.run()
	go e.heartbeatLoop()

	return e, nil
}

func (e *Engine) run() {
	defer close(e.done)

	err := readFramesReusable(
		e.session.ctx,
		e.conn,
		e.router.Handle,
	)

	e.mu.Lock()
	if e.err == nil {
		e.err = err
	}
	e.mu.Unlock()

	e.Close()
}

func (e *Engine) Open(
	ctx context.Context,
	mapping string,
) (*Stream, error) {
	if e.opener == nil {
		return nil, ErrSessionRole
	}

	return e.opener.Open(ctx, mapping)
}

func (e *Engine) Accept(
	ctx context.Context,
) (AcceptedStream, error) {
	if e.acceptor == nil {
		return AcceptedStream{}, ErrSessionRole
	}

	if ctx == nil {
		return AcceptedStream{},
			errors.New("context required")
	}

	select {
	case <-ctx.Done():
		return AcceptedStream{}, ctx.Err()

	case <-e.session.Done():
		return AcceptedStream{}, ErrSessionClosed

	case accepted := <-e.acceptor.Ready():
		if ctx.Err() != nil ||
			e.session.ctx.Err() != nil ||
			accepted.Stream.ctx.Err() != nil {

			accepted.Conn.Close()
			accepted.Stream.Reset()
			e.session.Remove(accepted.Stream.ID())

			if err := e.router.queueReset(
				accepted.Stream.ID(),
			); err != nil {
				e.Close()
			}

			return AcceptedStream{}, ErrStreamClosed
		}

		return accepted, nil
	}
}

func (e *Engine) Relay(
	stream *Stream,
	local net.Conn,
) error {
	return RelayTCP(
		e.session,
		stream,
		e.writer,
		local,
	)
}

func (e *Engine) Count() int {
	return e.session.Count()
}

func (e *Engine) Available() int {
	return e.session.Available()
}

func (e *Engine) Done() <-chan struct{} {
	return e.done
}

func (e *Engine) Err() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.err
}

func (e *Engine) Close() {
	e.closeOnce.Do(func() {
		e.session.Close()
		_ = e.writer.Close()
	})
}
