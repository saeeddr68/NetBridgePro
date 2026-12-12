package multiplex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestDiagnosticCause(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, "none"},
		{ErrHeartbeatWriteTimeout, "heartbeat_write_timeout"},
		{ErrHeartbeatTimeout, "heartbeat_timeout"},
		{context.DeadlineExceeded, "deadline_exceeded"},
		{context.Canceled, "context_canceled"},
		{io.EOF, "peer_eof"},
		{io.ErrUnexpectedEOF, "unexpected_eof"},
		{net.ErrClosed, "transport_closed"},
		{ErrSessionClosed, "session_closed"},
		{errors.New("private detail"), "other_error"},
		{fmt.Errorf("wrapped: %w", io.EOF), "peer_eof"},
	}

	for _, tc := range cases {
		if got := diagnosticCause(tc.err); got != tc.want {
			t.Fatalf("got %q want %q", got, tc.want)
		}
	}
}

func TestDiagnosticRateLimit(t *testing.T) {
	var d slotDiagnostics
	now := time.Unix(1000, 0)

	for _, event := range []string{
		"connected", "disconnected", "connect_failed",
	} {
		if ok, _ := d.allow(event, now); !ok {
			t.Fatal("first event rejected")
		}

		for i := 0; i < 1000; i++ {
			if ok, _ := d.allow(event, now.Add(time.Second)); ok {
				t.Fatal("rate limit exceeded")
			}
		}

		ok, skipped := d.allow(event, now.Add(diagnosticInterval))

		if !ok || skipped != 1000 {
			t.Fatalf("allowed=%v skipped=%d", ok, skipped)
		}
	}
}

func TestDiagnosticSlotIsolation(t *testing.T) {
	var first, second slotDiagnostics
	now := time.Unix(1000, 0)

	if ok, _ := first.allow("connected", now); !ok {
		t.Fatal("first slot rejected")
	}

	if ok, _ := second.allow("connected", now); !ok {
		t.Fatal("second slot rejected")
	}

	if ok, _ := first.allow("unknown", now); ok {
		t.Fatal("unknown event accepted")
	}
}

func TestDiagnosticQueueOverflow(t *testing.T) {
	var d slotDiagnostics
	queue := make(chan diagnosticEvent, 1)

	if !d.enqueue(queue, diagnosticEvent{slot: 1}) {
		t.Fatal("initial enqueue failed")
	}

	for i := 0; i < 10000; i++ {
		if d.enqueue(queue, diagnosticEvent{slot: 1}) {
			t.Fatal("full queue accepted event")
		}
	}

	if d.dropped != 10000 {
		t.Fatalf("unexpected drop count: %d", d.dropped)
	}

	<-queue

	if !d.enqueue(queue, diagnosticEvent{slot: 1}) {
		t.Fatal("queue did not recover")
	}

	record := <-queue

	if record.dropped != 10000 || d.dropped != 0 {
		t.Fatal("drop accounting failed")
	}

	if !d.enqueue(queue, diagnosticEvent{slot: 1}) {
		t.Fatal("next enqueue failed")
	}

	if record := <-queue; record.dropped != 0 {
		t.Fatal("drop count was not reset")
	}
}

func TestDiagnosticQueueSlotIsolation(t *testing.T) {
	var first, second slotDiagnostics
	queue := make(chan diagnosticEvent, 1)

	first.enqueue(queue, diagnosticEvent{slot: 1})
	second.enqueue(queue, diagnosticEvent{slot: 2})

	if first.dropped != 0 || second.dropped != 1 {
		t.Fatal("drop counters are not isolated")
	}

	<-queue

	if !second.enqueue(queue, diagnosticEvent{slot: 2}) {
		t.Fatal("second slot did not recover")
	}

	record := <-queue

	if record.slot != 2 || record.dropped != 1 {
		t.Fatal("incorrect slot drop report")
	}
}
