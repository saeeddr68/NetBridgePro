package multiplex

import (
	"context"
	"strings"
	"testing"

	"netbridgepro/internal/protocol"
)

func TestControlOpenRequest(t *testing.T) {
	f, err := OpenRequest(1, "tcp-main")
	if err != nil {
		t.Fatal(err)
	}

	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}

	mapping, err := ParseOpenRequest(f)

	if err != nil || mapping != "tcp-main" {
		t.Fatal("mapping mismatch")
	}
}

func TestControlOpenInvalid(t *testing.T) {
	for _, mapping := range []string{
		"",
		strings.Repeat("x", 65),
		"bad\nname",
		"bad\x00name",
		string([]byte{0xff}),
	} {
		if _, err := OpenRequest(
			1, mapping,
		); err == nil {
			t.Fatal("invalid mapping accepted")
		}
	}

	if _, err := OpenRequest(
		0, "tcp-main",
	); err == nil {
		t.Fatal("zero stream ID accepted")
	}

	if _, err := ParseOpenRequest(
		protocol.Frame{
			Type:     protocol.TypeOpen,
			StreamID: 1,
		},
	); err == nil {
		t.Fatal("ACK accepted as request")
	}
}

func TestControlAcknowledgement(t *testing.T) {
	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	f, err := OpenAcknowledgement(1)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.AcceptAcknowledgement(f); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamOpen {
		t.Fatal("stream not activated")
	}

	if err := s.AcceptAcknowledgement(f); err == nil {
		t.Fatal("duplicate ACK accepted")
	}
}

func TestControlWrongAcknowledgement(t *testing.T) {
	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	frames := []protocol.Frame{
		{
			Type:     protocol.TypeOpen,
			StreamID: 2,
		},
		{
			Type:     protocol.TypeOpen,
			StreamID: 1,
			Payload:  []byte("tcp-main"),
		},
		{
			Type:     protocol.TypeData,
			StreamID: 1,
		},
	}

	for _, f := range frames {
		if err := s.AcceptAcknowledgement(f); err == nil {
			t.Fatal("invalid ACK accepted")
		}
	}

	if s.State() != StreamOpening {
		t.Fatal("invalid ACK changed state")
	}
}

func TestControlReset(t *testing.T) {
	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	f, err := ResetFrame(1)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Dispatch(f); err != nil {
		t.Fatal(err)
	}

	if s.State() != StreamReset {
		t.Fatal("stream reset failed")
	}

	select {
	case <-s.Done():
	default:
		t.Fatal("stream not cancelled")
	}

	if _, err := ResetFrame(0); err == nil {
		t.Fatal("zero reset ID accepted")
	}
}
