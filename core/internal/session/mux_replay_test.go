package session

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
	"netbridgepro/internal/security"
)

func TestMuxReplayProtection(t *testing.T) {
	sc, cc := testConfigs(t)

	server, err := NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	s, c, se, ce := establishPair(t, server, client)

	if s != nil {
		defer s.Conn.Close()
	}

	if c != nil {
		defer c.Conn.Close()
	}

	if se != nil || ce != nil || s == nil || c == nil {
		t.Fatalf("initial session failed: %v %v", se, ce)
	}

	if s.ID != c.ID {
		t.Fatal("initial session ID mismatch")
	}

	originalID := s.ID

	s.Conn.Close()
	c.Conn.Close()

	t.Log("Initial authenticated MUX session established")

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	type result struct {
		session *Session
		err     error
	}

	results := make(chan result, 1)

	go func() {
		raw, err := listener.Accept()
		if err != nil {
			results <- result{nil, err}
			return
		}

		session, err := server.Establish(ctx, raw)
		results <- result{session, err}
	}()

	dialer := net.Dialer{}

	raw, err := dialer.DialContext(
		ctx, "tcp", listener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	if err := raw.SetDeadline(
		time.Now().Add(4 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	secure, err := security.MuxSecureHandshake(
		ctx, raw, client.config.Clone(),
		false, 3*time.Second,
	)
	if err != nil {
		t.Fatalf("replay TLS handshake failed: %v", err)
	}
	defer secure.Close()

	t.Log("Fresh mutually authenticated TLS connection established")

	payload := append(
		append([]byte{}, originalID[:]...),
		[]byte(client.nodeID)...,
	)

	err = protocol.WriteFrame(secure, protocol.Frame{
		Type:    protocol.TypeHello,
		Payload: payload,
	})

	if err != nil {
		t.Fatalf("replay transmission failed: %v", err)
	}

	t.Log("Previously accepted session ID retransmitted")

	select {
	case r := <-results:
		if r.session != nil {
			r.session.Conn.Close()
			t.Fatal("replayed session accepted")
		}

		if !errors.Is(r.err, security.ErrReplayDetected) {
			t.Fatalf("unexpected rejection: %v", r.err)
		}

	case <-ctx.Done():
		t.Fatal("replay rejection timed out")
	}

	t.Log("Server explicitly rejected duplicate session ID")

	frame, err := protocol.ReadFrame(secure)

	if err == nil {
		t.Fatalf("unexpected response after replay: %+v", frame)
	}

	var netErr net.Error

	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("replayed connection was not closed")
	}

	t.Log("Replayed connection terminated without authorization")

	freshServer, freshClient, se, ce := establishPair(
		t, server, client,
	)

	if freshServer != nil {
		defer freshServer.Conn.Close()
	}

	if freshClient != nil {
		defer freshClient.Conn.Close()
	}

	if se != nil || ce != nil ||
		freshServer == nil || freshClient == nil {
		t.Fatalf("fresh session failed: %v %v", se, ce)
	}

	if freshServer.ID != freshClient.ID ||
		bytes.Equal(freshServer.ID[:], originalID[:]) {
		t.Fatal("fresh session identity invalid")
	}

	t.Log("Fresh authenticated session accepted after replay rejection")
}
