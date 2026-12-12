package multiplex

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func routerFixture(t *testing.T) (
	*Session, *Router, net.Conn,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	t.Cleanup(cancel)

	left, right := net.Pipe()

	t.Cleanup(func() {
		left.Close()
		right.Close()
	})

	stop := context.AfterFunc(ctx, func() {
		left.Close()
		right.Close()
	})
	t.Cleanup(func() { stop() })

	session, err := NewSession(ctx, 128, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	opener, err := NewOpener(session, writer)
	if err != nil {
		t.Fatal(err)
	}

	router, err := NewRouter(
		session, writer, opener, nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	return session, router, right
}

func routerActiveStream(
	t *testing.T,
	session *Session,
) *Stream {
	t.Helper()

	stream, err := session.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	if err := stream.Activate(); err != nil {
		t.Fatal(err)
	}

	return stream
}

func TestRouterLateFrames(t *testing.T) {
	session, router, _ := routerFixture(t)

	stream := routerActiveStream(t, session)
	id := stream.ID()

	session.Remove(id)

	frames := []protocol.Frame{
		{
			Type:     protocol.TypeData,
			StreamID: id,
			Payload:  []byte("late data"),
		},
		{
			Type:     protocol.TypeClose,
			StreamID: id,
		},
		{
			Type:     protocol.TypeWindowUpdate,
			StreamID: id,
			Payload:  []byte{0, 0, 0, 1},
		},
		{
			Type:     protocol.TypeOpen,
			StreamID: id,
		},
		{
			Type:     protocol.TypeError,
			StreamID: id,
		},
	}

	for _, frame := range frames {
		if err := router.Handle(frame); err != nil {
			t.Fatalf("late frame rejected: %v", err)
		}
	}

	if session.Count() != 0 {
		t.Fatal("retired stream recreated")
	}
}

func TestRouterResetIsolation(t *testing.T) {
	session, router, _ := routerFixture(t)

	a := routerActiveStream(t, session)
	b := routerActiveStream(t, session)

	reset, _ := ResetFrame(a.ID())

	if err := router.Handle(reset); err != nil {
		t.Fatal(err)
	}

	if _, ok := session.Lookup(a.ID()); ok {
		t.Fatal("reset stream retained")
	}

	if b.State() != StreamOpen {
		t.Fatal("unrelated stream affected")
	}

	if err := router.Handle(protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: b.ID(),
		Payload:  []byte("still working"),
	}); err != nil {
		t.Fatal(err)
	}

	if b.buffer.Len() != len("still working") {
		t.Fatal("data not delivered")
	}

	select {
	case <-session.Done():
		t.Fatal("session unexpectedly closed")
	default:
	}
}

func TestRouterFlowViolationIsolation(t *testing.T) {
	session, router, peer := routerFixture(t)

	a := routerActiveStream(t, session)
	b := routerActiveStream(t, session)

	invalid := protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: a.ID(),
		Payload:  make([]byte, MaxDataFrameSize+1),
	}

	if err := router.Handle(invalid); err != nil {
		t.Fatal(err)
	}

	frame, err := protocol.ReadFrame(peer)
	if err != nil {
		t.Fatal(err)
	}

	if frame.Type != protocol.TypeError ||
		frame.StreamID != a.ID() {
		t.Fatal("incorrect reset")
	}

	if _, ok := session.Lookup(a.ID()); ok {
		t.Fatal("invalid stream retained")
	}

	if b.State() != StreamOpen {
		t.Fatal("unrelated stream affected")
	}
}

func TestRouterUnknownStream(t *testing.T) {
	_, router, _ := routerFixture(t)

	err := router.Handle(protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 999,
		Payload:  []byte("unknown"),
	})

	if !errors.Is(err, ErrUnknownStream) {
		t.Fatalf("unexpected error: %v", err)
	}
}
