package multiplex

import (
	"context"
	"io"
	"testing"
)

func TestStreamLifecycle(t *testing.T) {
	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	if s.State() != StreamOpening || s.ID() != 1 {
		t.Fatal("incorrect initial state")
	}

	if err := s.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := s.CloseLocal(); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamHalfClosedLocal {
		t.Fatal("incorrect local half-close")
	}

	if err := s.CloseRemote(); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamClosed {
		t.Fatal("stream not closed")
	}
}

func TestStreamRemoteCloseDrain(t *testing.T) {
	s, err := NewStream(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	if err := s.Activate(); err != nil {
		t.Fatal(err)
	}

	if _, err := s.buffer.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}

	if err := s.CloseRemote(); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamHalfClosedRemote {
		t.Fatal("incorrect remote half-close")
	}

	if err := s.CloseLocal(); err != nil {
		t.Fatal(err)
	}

	result := make([]byte, 5)

	n, err := s.buffer.Read(s.ctx, result)

	if err != nil || n != 5 || string(result) != "hello" {
		t.Fatal("pending data lost")
	}

	if _, err := s.buffer.Read(s.ctx, result); err != io.EOF {
		t.Fatal("missing EOF")
	}
}

func TestStreamResetIsolation(t *testing.T) {
	a, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Dispose()

	b, err := NewStream(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Dispose()

	if err := b.Activate(); err != nil {
		t.Fatal(err)
	}

	a.Reset()

	if a.State() != StreamReset {
		t.Fatal("reset failed")
	}

	select {
	case <-a.Done():
	default:
		t.Fatal("reset did not cancel context")
	}

	if b.State() != StreamOpen {
		t.Fatal("unrelated stream affected")
	}

	if !b.sendWindow.TryAcquire(1024) {
		t.Fatal("unrelated window affected")
	}
}

func TestStreamInvalidTransitions(t *testing.T) {
	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	if err := s.CloseLocal(); err != ErrStreamState {
		t.Fatal("invalid transition accepted")
	}

	if err := s.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := s.Activate(); err != ErrStreamState {
		t.Fatal("duplicate activation accepted")
	}

	s.Reset()

	if err := s.Activate(); err != ErrStreamState {
		t.Fatal("reset stream reactivated")
	}
}

func TestStreamInvalidID(t *testing.T) {
	if _, err := NewStream(
		context.Background(), 0,
	); err == nil {
		t.Fatal("zero ID accepted")
	}
}
