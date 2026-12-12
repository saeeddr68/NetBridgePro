package multiplex

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestReaderNetworkDispatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	s, err := NewSession(ctx, 128, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	a, err := s.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	b, err := s.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	if err := a.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := b.Activate(); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 1)

	go func() {
		defer s.Close()
		result <- ReadFrames(ctx, right, s.Dispatch)
	}()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	frames := []protocol.Frame{
		{
			Type:     protocol.TypeData,
			StreamID: a.ID(),
			Payload:  []byte("first-"),
		},
		{
			Type:     protocol.TypeData,
			StreamID: b.ID(),
			Payload:  []byte("second"),
		},
		{
			Type:     protocol.TypeData,
			StreamID: a.ID(),
			Payload:  []byte("stream"),
		},
	}

	for _, frame := range frames {
		if err := writer.Write(frame); err != nil {
			t.Fatal(err)
		}
	}

	for _, item := range []struct {
		stream   *Stream
		expected string
	}{
		{a, "first-stream"},
		{b, "second"},
	} {
		data := make([]byte, len(item.expected))
		offset := 0

		for offset < len(data) {
			n, err := item.stream.buffer.Read(
				ctx, data[offset:],
			)

			if err != nil {
				t.Fatal(err)
			}

			offset += n
		}

		if string(data) != item.expected {
			t.Fatal("stream routing failure")
		}
	}

	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader shutdown timeout")
	}
}

func TestReaderTransportFailure(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()

	left.Close()

	err := ReadFrames(
		context.Background(),
		right,
		func(protocol.Frame) error {
			return nil
		},
	)

	if err == nil {
		t.Fatal("transport failure ignored")
	}
}

func TestReaderHandlerFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	expected := errors.New("handler failure")
	result := make(chan error, 1)

	go func() {
		result <- ReadFrames(
			ctx, right,
			func(protocol.Frame) error {
				return expected
			},
		)
	}()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	if err := writer.Write(protocol.Frame{
		Type: protocol.TypePing,
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-result:
		if !errors.Is(err, expected) {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("reader timeout")
	}
}
