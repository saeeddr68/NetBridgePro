package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type controlSessionMock struct {
	done  chan struct{}
	once  sync.Once
	calls atomic.Int32
	fail  bool
}

func newControlSessionMock() *controlSessionMock {
	return &controlSessionMock{
		done: make(chan struct{}),
	}
}

func (m *controlSessionMock) Done() <-chan struct{} {
	return m.done
}

func (m *controlSessionMock) Close() {
	m.once.Do(func() {
		close(m.done)
	})
}

func (m *controlSessionMock) Call(
	_ context.Context,
	_ controlTransportRequest,
) error {
	m.calls.Add(1)

	if m.fail {
		m.Close()
		return errors.New("response lost")
	}

	return nil
}

func controlSessionTestRequest(
	t *testing.T,
) controlTransportRequest {
	t.Helper()

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	return controlTransportRequest{
		Version: 1,
		ID:      id,
		Action:  "status",
	}
}

func TestControlSessionOffline(t *testing.T) {
	s := newControlSessionSupervisor()
	defer s.Close()

	ctx := context.Background()

	if s.Connected() {
		t.Fatal("unexpected active session")
	}

	if !errors.Is(
		s.Call(ctx, controlSessionTestRequest(t)),
		errControlOffline,
	) {
		t.Fatal("offline state concealed")
	}

	timeout, cancel := context.WithTimeout(
		ctx, 10*time.Millisecond,
	)
	defer cancel()

	if s.WaitReady(timeout) == nil {
		t.Fatal("offline wait returned success")
	}
}

func TestControlSessionRejectDuplicate(t *testing.T) {
	s := newControlSessionSupervisor()
	defer s.Close()

	first := newControlSessionMock()
	second := newControlSessionMock()

	if _, err := s.Attach(first); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Attach(second); err == nil {
		t.Fatal("duplicate session accepted")
	}

	select {
	case <-second.Done():
	default:
		t.Fatal("duplicate session not closed")
	}

	if !s.Connected() {
		t.Fatal("active session lost")
	}
}

func TestControlSessionStaleDetach(t *testing.T) {
	s := newControlSessionSupervisor()
	defer s.Close()

	first := newControlSessionMock()

	old, err := s.Attach(first)
	if err != nil {
		t.Fatal(err)
	}

	first.Close()

	second := newControlSessionMock()

	if _, err := s.Attach(second); err != nil {
		t.Fatal(err)
	}

	s.detach(old)

	if !s.Connected() {
		t.Fatal("old session removed new session")
	}

	if err := s.Call(
		context.Background(),
		controlSessionTestRequest(t),
	); err != nil {
		t.Fatal(err)
	}

	if second.calls.Load() != 1 {
		t.Fatal("request did not reach new session")
	}
}

func TestControlSessionNoAutomaticReplay(t *testing.T) {
	s := newControlSessionSupervisor()
	defer s.Close()

	first := newControlSessionMock()
	first.fail = true

	if _, err := s.Attach(first); err != nil {
		t.Fatal(err)
	}

	req := controlSessionTestRequest(t)
	req.Action = "apply"

	if s.Call(context.Background(), req) == nil {
		t.Fatal("uncertain outcome concealed")
	}

	second := newControlSessionMock()

	if _, err := s.Attach(second); err != nil {
		t.Fatal(err)
	}

	if first.calls.Load() != 1 ||
		second.calls.Load() != 0 {
		t.Fatal("mutating request replayed")
	}
}

func TestControlSessionReconnect(t *testing.T) {
	s := newControlSessionSupervisor()
	defer s.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	var attempts atomic.Int32

	sessions := make(chan *controlSessionMock, 8)
	finished := make(chan error, 1)

	dial := func(
		ctx context.Context,
	) (controlManagedSession, error) {
		if attempts.Add(1) <= 2 {
			return nil, errors.New("temporary outage")
		}

		session := newControlSessionMock()

		select {
		case sessions <- session:
			return session, nil
		case <-ctx.Done():
			session.Close()
			return nil, ctx.Err()
		}
	}

	go func() {
		finished <- s.Run(
			ctx, dial,
			5*time.Millisecond,
			20*time.Millisecond,
		)
	}()

	next := func() *controlSessionMock {
		t.Helper()

		select {
		case session := <-sessions:
			return session
		case <-ctx.Done():
			t.Fatal("reconnect timed out")
			return nil
		}
	}

	first := next()

	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}

	first.Close()

	second := next()

	if first == second {
		t.Fatal("old session reused")
	}

	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}

	if err := s.Call(
		ctx, controlSessionTestRequest(t),
	); err != nil {
		t.Fatal(err)
	}

	if second.calls.Load() != 1 {
		t.Fatal("new session not used")
	}

	cancel()

	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("supervisor failed to stop")
	}

	if s.Connected() {
		t.Fatal("session remained connected")
	}
}

func TestControlSessionRejectUnsafeDial(t *testing.T) {
	if _, err := controlSessionTCPDial(
		"127.0.0.1:9443", nil, nil,
	); err == nil {
		t.Fatal("unsafe TLS settings accepted")
	}
}

func TestControlSessionClosed(t *testing.T) {
	s := newControlSessionSupervisor()
	s.Close()

	session := newControlSessionMock()

	if _, err := s.Attach(session); err == nil {
		t.Fatal("closed supervisor accepted session")
	}

	select {
	case <-session.Done():
	default:
		t.Fatal("rejected session leaked")
	}

	if s.WaitReady(context.Background()) == nil {
		t.Fatal("closed supervisor reported ready")
	}
}
