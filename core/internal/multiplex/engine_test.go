package multiplex

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func enginePair(t *testing.T) (
	context.Context, *Engine, *Engine, net.Listener,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	t.Cleanup(cancel)

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	left, right := net.Pipe()

	t.Cleanup(func() {
		left.Close()
		right.Close()
	})

	a, err := NewEngine(
		ctx, left, 128, true, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)

	b, err := NewEngine(
		ctx, right, 128, false,
		map[string]string{
			"tcp-main": listener.Addr().String(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)

	return ctx, a, b, listener
}

func waitEngineDone(t *testing.T, e *Engine) {
	t.Helper()

	select {
	case <-e.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("engine shutdown timed out")
	}
}

func TestEngineStartup(t *testing.T) {
	_, a, b, _ := enginePair(t)

	for _, engine := range []*Engine{a, b} {
		if engine.Count() != 0 {
			t.Fatal("unexpected active streams")
		}

		if engine.Available() != 128 {
			t.Fatal("incorrect initial capacity")
		}

		select {
		case <-engine.Done():
			t.Fatal("engine closed unexpectedly")
		default:
		}
	}
}

func TestEngineOpenAccept(t *testing.T) {
	ctx, a, b, listener := enginePair(t)

	stream, err := a.Open(ctx, "tcp-main")
	if err != nil {
		t.Fatal(err)
	}

	accepted, err := b.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Conn.Close()

	listener.(*net.TCPListener).SetDeadline(
		time.Now().Add(3 * time.Second),
	)

	target, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	if stream.ID() != accepted.Stream.ID() {
		t.Fatal("stream ID mismatch")
	}

	if stream.State() != StreamOpen ||
		accepted.Stream.State() != StreamOpen {
		t.Fatal("stream not active")
	}

	if a.Count() != 1 || b.Count() != 1 {
		t.Fatal("incorrect active stream count")
	}

	if a.Available() != 127 ||
		b.Available() != 127 {
		t.Fatal("incorrect remaining capacity")
	}

	a.Close()

	waitEngineDone(t, a)
	waitEngineDone(t, b)

	if a.Count() != 0 || b.Count() != 0 {
		t.Fatal("stream resources retained")
	}

	t.Log("Open, ACK, local dial and cleanup verified")
}

func TestEngineTransportFailure(t *testing.T) {
	_, a, b, _ := enginePair(t)

	a.conn.Close()

	waitEngineDone(t, a)
	waitEngineDone(t, b)

	if a.Available() != 0 ||
		b.Available() != 0 {
		t.Fatal("closed engine still available")
	}

	if a.Err() == nil || b.Err() == nil {
		t.Fatal("transport failure not recorded")
	}
}

func TestEngineContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	left, right := net.Pipe()
	defer right.Close()

	engine, err := NewEngine(
		ctx, left, 128, true, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	cancel()

	waitEngineDone(t, engine)

	if engine.Count() != 0 ||
		engine.Available() != 0 {
		t.Fatal("cancelled engine retained resources")
	}

	engine.Close()
	engine.Close()
}

func TestEngineRoleRestrictions(t *testing.T) {
	ctx, a, b, _ := enginePair(t)

	if _, err := a.Accept(ctx); !errors.Is(err, ErrSessionRole) {
		t.Fatalf("unexpected accept result: %v", err)
	}

	if _, err := b.Open(ctx, "tcp-main"); !errors.Is(err, ErrSessionRole) {
		t.Fatalf("unexpected open result: %v", err)
	}
}
