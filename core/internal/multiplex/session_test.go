package multiplex

import (
	"context"
	"fmt"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestSessionDispatchIsolation(t *testing.T) {
	s, err := NewSession(
		context.Background(), 128, true,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	streams := make([]*Stream, 128)

	for i := range streams {
		stream, err := s.Allocate()
		if err != nil {
			t.Fatal(err)
		}

		if err := stream.Activate(); err != nil {
			t.Fatal(err)
		}

		streams[i] = stream
	}

	if s.Count() != 128 || s.Available() != 0 {
		t.Fatal("incorrect session capacity")
	}

	if _, err := s.Allocate(); err != ErrStreamLimit {
		t.Fatal("session capacity exceeded")
	}

	for _, stream := range streams {
		payload := []byte(fmt.Sprintf(
			"stream-%d", stream.ID(),
		))

		err := s.Dispatch(protocol.Frame{
			Type:     protocol.TypeData,
			StreamID: stream.ID(),
			Payload:  payload,
		})

		if err != nil {
			t.Fatal(err)
		}
	}

	for _, stream := range streams {
		expected := fmt.Sprintf(
			"stream-%d", stream.ID(),
		)

		data := make([]byte, len(expected))

		n, err := stream.buffer.Read(stream.ctx, data)

		if err != nil ||
			n != len(expected) ||
			string(data) != expected {
			t.Fatal("stream routing failure")
		}
	}

	s.Remove(streams[0].ID())

	if s.Count() != 127 || s.Available() != 1 {
		t.Fatal("capacity not released")
	}

	if streams[1].State() != StreamOpen {
		t.Fatal("unrelated stream affected")
	}

	t.Log("128 independent streams verified")
}

func TestSessionRoles(t *testing.T) {
	server, err := NewSession(
		context.Background(), 128, true,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	client, err := NewSession(
		context.Background(), 128, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if _, err := server.Register(1); err != ErrSessionRole {
		t.Fatal("invalid server operation accepted")
	}

	if _, err := client.Allocate(); err != ErrSessionRole {
		t.Fatal("invalid client operation accepted")
	}

	stream, err := server.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	remote, err := client.Register(stream.ID())
	if err != nil {
		t.Fatal(err)
	}

	if remote.ID() != stream.ID() {
		t.Fatal("stream ID mismatch")
	}

	client.Remove(remote.ID())

	if _, err := client.Register(
		remote.ID(),
	); err != ErrStreamExists {
		t.Fatal("remote ID reused")
	}
}

func TestSessionShutdown(t *testing.T) {
	s, err := NewSession(
		context.Background(), 128, true,
	)
	if err != nil {
		t.Fatal(err)
	}

	stream, err := s.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	s.Close()

	if s.Count() != 0 || s.Available() != 0 {
		t.Fatal("session resources retained")
	}

	select {
	case <-stream.Done():
	default:
		t.Fatal("stream not cancelled")
	}

	if _, err := s.Allocate(); err != ErrSessionClosed {
		t.Fatal("allocation after shutdown")
	}

	s.Close()
}

func TestSessionParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	s, err := NewSession(ctx, 128, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.Allocate(); err != nil {
		t.Fatal(err)
	}

	cancel()

	deadline := time.Now().Add(time.Second)

	for s.Count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("session cleanup timeout")
		}

		time.Sleep(time.Millisecond)
	}

	if s.Available() != 0 {
		t.Fatal("cancelled session available")
	}
}

func TestSessionUnknownStream(t *testing.T) {
	s, err := NewSession(
		context.Background(), 128, true,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	err = s.Dispatch(protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 999,
		Payload:  []byte("invalid"),
	})

	if err != ErrUnknownStream {
		t.Fatal("unknown stream accepted")
	}
}
