package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

var errControlOffline = errors.New(
	"control peer offline",
)

type controlManagedSession interface {
	controlDuplexCaller
	Done() <-chan struct{}
	Close()
}

type controlSessionDial func(
	context.Context,
) (controlManagedSession, error)

func (d *controlDuplex) Done() <-chan struct{} {
	return d.ctx.Done()
}

var _ controlManagedSession = (*controlDuplex)(nil)

type controlSessionEntry struct {
	session controlManagedSession
}

type controlSessionSupervisor struct {
	mu      sync.Mutex
	current *controlSessionEntry
	changed chan struct{}
	closed  bool
	running bool
}

var _ controlDuplexCaller = (*controlSessionSupervisor)(nil)

func newControlSessionSupervisor() *controlSessionSupervisor {
	return &controlSessionSupervisor{
		changed: make(chan struct{}),
	}
}

func (s *controlSessionSupervisor) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *controlSessionSupervisor) Attach(
	session controlManagedSession,
) (*controlSessionEntry, error) {
	if session == nil {
		return nil, errors.New("session required")
	}

	select {
	case <-session.Done():
		return nil, errControlOffline
	default:
	}

	s.mu.Lock()

	if s.closed {
		s.mu.Unlock()
		session.Close()
		return nil, errors.New("supervisor closed")
	}

	if s.current != nil {
		select {
		case <-s.current.session.Done():
		default:
			s.mu.Unlock()
			session.Close()
			return nil, errors.New("active session exists")
		}
	}

	entry := &controlSessionEntry{
		session: session,
	}

	s.current = entry
	s.notifyLocked()
	s.mu.Unlock()

	go func() {
		<-session.Done()
		s.detach(entry)
	}()

	return entry, nil
}

func (s *controlSessionSupervisor) detach(
	entry *controlSessionEntry,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.current == entry {
		s.current = nil
		s.notifyLocked()
	}
}

func (s *controlSessionSupervisor) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.current == nil {
		return false
	}

	select {
	case <-s.current.session.Done():
		return false
	default:
		return true
	}
}

func (s *controlSessionSupervisor) WaitReady(
	ctx context.Context,
) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		s.mu.Lock()

		if s.closed {
			s.mu.Unlock()
			return errors.New("supervisor closed")
		}

		entry := s.current
		changed := s.changed

		if entry != nil {
			select {
			case <-entry.session.Done():
			default:
				s.mu.Unlock()
				return nil
			}
		}

		s.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (s *controlSessionSupervisor) Call(
	ctx context.Context,
	req controlTransportRequest,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := controlTransportValidate(req); err != nil {
		return err
	}

	s.mu.Lock()
	entry := s.current
	closed := s.closed
	s.mu.Unlock()

	if closed || entry == nil {
		return errControlOffline
	}

	select {
	case <-entry.session.Done():
		return errControlOffline
	default:
	}

	// Never replay a mutating request automatically.
	// The durable coordinator resolves uncertain outcomes.
	return entry.session.Call(ctx, req)
}

func (s *controlSessionSupervisor) Close() {
	s.mu.Lock()

	if s.closed {
		s.mu.Unlock()
		return
	}

	s.closed = true
	entry := s.current
	s.current = nil
	s.notifyLocked()
	s.mu.Unlock()

	if entry != nil {
		entry.session.Close()
	}
}

func controlSessionPause(
	ctx context.Context,
	delay time.Duration,
) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *controlSessionSupervisor) Run(
	ctx context.Context,
	dial controlSessionDial,
	minimum, maximum time.Duration,
) error {
	if dial == nil ||
		minimum <= 0 ||
		maximum < minimum ||
		maximum > time.Minute {
		return errors.New("invalid reconnect settings")
	}

	s.mu.Lock()

	if s.closed || s.running {
		s.mu.Unlock()
		return errors.New("supervisor unavailable")
	}

	s.running = true
	s.mu.Unlock()

	defer func() {
		s.Close()
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	delay := minimum

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()

		if closed {
			return nil
		}

		session, err := dial(ctx)

		if err == nil && session == nil {
			err = errors.New("empty dial result")
		}

		if err == nil {
			entry, attachErr := s.Attach(session)

			if attachErr == nil {
				delay = minimum

				select {
				case <-ctx.Done():
					session.Close()
					return ctx.Err()

				case <-session.Done():
					s.detach(entry)
				}
			} else {
				session.Close()
			}
		} else if session != nil {
			session.Close()
		}

		if err := controlSessionPause(ctx, delay); err != nil {
			return err
		}

		if delay < maximum {
			if delay > maximum/2 {
				delay = maximum
			} else {
				delay *= 2
			}
		}
	}
}

func controlSessionTCPDial(
	address string,
	cfg *tls.Config,
	handler controlTransportHandler,
) (controlSessionDial, error) {
	host, port, err := net.SplitHostPort(address)

	if err != nil ||
		host == "" ||
		port == "" ||
		cfg == nil ||
		handler == nil ||
		cfg.InsecureSkipVerify ||
		cfg.VerifyConnection == nil ||
		cfg.RootCAs == nil ||
		cfg.ServerName == "" ||
		len(cfg.Certificates) == 0 ||
		cfg.MinVersion != tls.VersionTLS13 ||
		cfg.MaxVersion != tls.VersionTLS13 {
		return nil, errors.New("invalid secure dial settings")
	}

	trusted := cfg.Clone()

	return func(
		ctx context.Context,
	) (controlManagedSession, error) {
		dialer := net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 15 * time.Second,
		}

		raw, err := dialer.DialContext(
			ctx, "tcp", address,
		)

		if err != nil {
			return nil, err
		}

		session, err := newControlDuplex(
			ctx, raw, trusted.Clone(),
			false, handler,
		)

		if err != nil {
			raw.Close()
			return nil, err
		}

		return session, nil
	}, nil
}
