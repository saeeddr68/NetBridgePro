package multiplex

import (
	"context"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestAcceptorLocalTarget(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	stop := context.AfterFunc(ctx, func() {
		left.Close()
		right.Close()
	})
	defer stop()

	session, err := NewSession(ctx, 128, false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	acceptor, err := NewAcceptor(
		session, writer,
		map[string]string{
			"tcp-main": listener.Addr().String(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	request, _ := OpenRequest(1, "tcp-main")

	handled, err := acceptor.Handle(request)
	if err != nil || !handled {
		t.Fatalf("open failed: %v", err)
	}

	ack, err := protocol.ReadFrame(right)
	if err != nil {
		t.Fatal(err)
	}

	if ack.Type != protocol.TypeOpen ||
		ack.StreamID != 1 ||
		len(ack.Payload) != 0 {
		t.Fatal("invalid acknowledgement")
	}

	select {
	case accepted := <-acceptor.Ready():
		defer accepted.Conn.Close()

		if accepted.Stream.State() != StreamOpen {
			t.Fatal("stream not active")
		}

	case <-ctx.Done():
		t.Fatal("target acceptance timed out")
	}

	session.Remove(1)
}

func TestAcceptorUnknownMapping(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	stop := context.AfterFunc(ctx, func() {
		left.Close()
		right.Close()
	})
	defer stop()

	session, err := NewSession(ctx, 128, false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	acceptor, err := NewAcceptor(
		session, writer,
		map[string]string{
			"tcp-main": "127.0.0.1:9090",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	request, _ := OpenRequest(1, "unknown")

	handled, err := acceptor.Handle(request)
	if err != nil || !handled {
		t.Fatalf("unexpected result: %v", err)
	}

	frame, err := protocol.ReadFrame(right)
	if err != nil {
		t.Fatal(err)
	}

	if frame.Type != protocol.TypeError ||
		frame.StreamID != 1 {
		t.Fatal("missing reset frame")
	}

	if session.Count() != 0 {
		t.Fatal("rejected stream retained")
	}

	select {
	case <-session.Done():
		t.Fatal("session unexpectedly closed")
	default:
	}
}

func TestAcceptorRejectExternalTarget(t *testing.T) {
	session, err := NewSession(
		context.Background(), 128, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{
		"192.0.2.10:443",
		"example.com:443",
		"0.0.0.0:9090",
		"127.0.0.1:0",
	} {
		_, err := NewAcceptor(
			session, writer,
			map[string]string{
				"tcp-main": target,
			},
		)

		if err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
	}
}
