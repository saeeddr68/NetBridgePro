package multiplex

import (
	"context"
	"encoding/binary"
	"io"
	"testing"

	"netbridgepro/internal/protocol"
)

func newDispatchStream(t *testing.T) *Stream {
	t.Helper()

	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(s.Dispose)

	if err := s.Activate(); err != nil {
		t.Fatal(err)
	}

	return s
}

func TestDispatchDataAndCredit(t *testing.T) {
	s := newDispatchStream(t)

	err := s.Dispatch(protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 1,
		Payload:  []byte("hello"),
	})

	if err != nil {
		t.Fatal(err)
	}

	if s.recvWindow.Available() != InitialStreamWindow-5 {
		t.Fatal("receive credit not deducted")
	}

	data := make([]byte, 5)

	n, err := s.buffer.Read(s.ctx, data)

	if err != nil || n != 5 || string(data) != "hello" {
		t.Fatal("incorrect received data")
	}

	frame, err := s.ReturnCredit(uint32(n))
	if err != nil {
		t.Fatal(err)
	}

	if frame.Type != protocol.TypeWindowUpdate ||
		frame.StreamID != 1 ||
		binary.BigEndian.Uint32(frame.Payload) != 5 {
		t.Fatal("invalid window update")
	}

	if s.recvWindow.Available() != InitialStreamWindow {
		t.Fatal("credit not restored")
	}
}

func TestDispatchFlowViolation(t *testing.T) {
	s := newDispatchStream(t)

	frame := protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 1,
		Payload:  make([]byte, MaxDataFrameSize),
	}

	for i := 0; i < InitialStreamWindow/MaxDataFrameSize; i++ {
		if err := s.Dispatch(frame); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.Dispatch(frame); err != ErrFlowViolation {
		t.Fatalf("unexpected error: %v", err)
	}

	if s.buffer.Len() != InitialStreamWindow {
		t.Fatal("buffer limit violated")
	}
}

func TestDispatchWindowUpdate(t *testing.T) {
	s := newDispatchStream(t)

	if !s.sendWindow.TryAcquire(1024) {
		t.Fatal("credit acquisition failed")
	}

	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, 1024)

	frame := protocol.Frame{
		Type:     protocol.TypeWindowUpdate,
		StreamID: 1,
		Payload:  payload,
	}

	if err := s.Dispatch(frame); err != nil {
		t.Fatal(err)
	}

	if s.sendWindow.Available() != InitialStreamWindow {
		t.Fatal("send credit not restored")
	}

	if err := s.Dispatch(frame); err != ErrWindowOverflow {
		t.Fatal("excess credit accepted")
	}
}

func TestDispatchHalfClose(t *testing.T) {
	s := newDispatchStream(t)

	if err := s.Dispatch(protocol.Frame{
		Type:     protocol.TypeClose,
		StreamID: 1,
	}); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamHalfClosedRemote {
		t.Fatal("incorrect stream state")
	}

	if _, err := s.buffer.Read(
		s.ctx, make([]byte, 1),
	); err != io.EOF {
		t.Fatal("missing EOF")
	}

	if err := s.Dispatch(protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 1,
		Payload:  []byte("x"),
	}); err != ErrStreamState {
		t.Fatal("data accepted after remote close")
	}
}

func TestDispatchInvalidFrames(t *testing.T) {
	s := newDispatchStream(t)

	frames := []protocol.Frame{
		{
			Type:     protocol.TypeData,
			StreamID: 2,
			Payload:  []byte("x"),
		},
		{
			Type:     protocol.TypeData,
			StreamID: 1,
		},
		{
			Type:     protocol.TypeData,
			StreamID: 1,
			Payload:  make([]byte, MaxDataFrameSize+1),
		},
		{
			Type:     protocol.TypeWindowUpdate,
			StreamID: 1,
			Payload:  []byte{1},
		},
		{
			Type:     protocol.TypeClose,
			StreamID: 1,
			Payload:  []byte{1},
		},
	}

	for _, frame := range frames {
		if err := s.Dispatch(frame); err == nil {
			t.Fatal("invalid frame accepted")
		}
	}
}

func TestDispatchReset(t *testing.T) {
	s := newDispatchStream(t)

	if err := s.Dispatch(protocol.Frame{
		Type:     protocol.TypeError,
		StreamID: 1,
	}); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamReset {
		t.Fatal("reset failed")
	}
}
