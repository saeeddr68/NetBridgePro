package multiplex

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestReusableReaderStreamOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	if err := left.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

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

	for _, stream := range []*Stream{a, b} {
		if err := stream.Activate(); err != nil {
			t.Fatal(err)
		}
	}

	writer, err := NewFrameWriter(right)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	opener, err := NewOpener(s, writer)
	if err != nil {
		t.Fatal(err)
	}

	router, err := NewRouter(s, writer, opener, nil)
	if err != nil {
		t.Fatal(err)
	}

	processed := make(chan struct{}, 4)
	result := make(chan error, 1)

	go func() {
		result <- readFramesReusable(
			ctx, right,
			func(f protocol.Frame) error {
				if err := router.Handle(f); err != nil {
					return err
				}
				processed <- struct{}{}
				return nil
			},
		)
	}()

	frames := []protocol.Frame{
		{Type: protocol.TypeData, StreamID: a.ID(),
			Payload: bytes.Repeat([]byte{0x11}, 16384)},
		{Type: protocol.TypeData, StreamID: b.ID(),
			Payload: bytes.Repeat([]byte{0x22}, 16384)},
		{Type: protocol.TypeData, StreamID: a.ID(),
			Payload: bytes.Repeat([]byte{0x33}, 16384)},
		{Type: protocol.TypeData, StreamID: b.ID(),
			Payload: bytes.Repeat([]byte{0x44}, 16384)},
	}

	for _, frame := range frames {
		if err := protocol.WriteFrame(left, frame); err != nil {
			t.Fatal(err)
		}
	}

	for range frames {
		select {
		case <-processed:
		case err := <-result:
			t.Fatalf("reader stopped: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	for _, item := range []struct {
		stream        *Stream
		first, second byte
	}{
		{a, 0x11, 0x33},
		{b, 0x22, 0x44},
	} {
		want := append(
			bytes.Repeat([]byte{item.first}, 16384),
			bytes.Repeat([]byte{item.second}, 16384)...,
		)

		got := make([]byte, len(want))

		for offset := 0; offset < len(got); {
			n, err := item.stream.buffer.Read(ctx, got[offset:])
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				t.Fatal("reader made no progress")
			}
			offset += n
		}

		if !bytes.Equal(got, want) {
			t.Fatal("borrowed payload corrupted stream data")
		}
	}

	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected reader result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader shutdown timeout")
	}

	t.Log("Interleaved stream data ownership: VERIFIED")
}

func TestPublicReaderRetainsFrameOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	if err := left.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	received := make(chan protocol.Frame, 2)
	result := make(chan error, 1)

	go func() {
		result <- ReadFrames(ctx, right,
			func(f protocol.Frame) error {
				received <- f
				return nil
			},
		)
	}()

	for _, payload := range []string{"first", "other"} {
		if err := protocol.WriteFrame(left, protocol.Frame{
			Type:     protocol.TypeData,
			StreamID: 1,
			Payload:  []byte(payload),
		}); err != nil {
			t.Fatal(err)
		}
	}

	var frames []protocol.Frame

	for i := 0; i < 2; i++ {
		select {
		case f := <-received:
			frames = append(frames, f)
		case err := <-result:
			t.Fatalf("reader stopped: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	if string(frames[0].Payload) != "first" ||
		string(frames[1].Payload) != "other" {
		t.Fatal("public reader ownership changed")
	}

	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("reader shutdown timeout")
	}

	t.Log("Public reader ownership: VERIFIED")
}
