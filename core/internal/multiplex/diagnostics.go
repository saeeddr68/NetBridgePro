package multiplex

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"time"
)

const diagnosticInterval = 30 * time.Second

type slotDiagnostics struct {
	outageSince time.Time
	failures    uint64
	last        [3]time.Time
	suppressed  [3]uint64
	dropped     uint64
}

func (d *slotDiagnostics) allow(event string, now time.Time) (bool, uint64) {
	var index int

	switch event {
	case "connected":
		index = 0
	case "disconnected":
		index = 1
	case "connect_failed":
		index = 2
	default:
		return false, 0
	}

	previous := d.last[index]

	if !previous.IsZero() && now.Sub(previous) < diagnosticInterval {
		d.suppressed[index]++
		return false, 0
	}

	skipped := d.suppressed[index]
	d.suppressed[index] = 0
	d.last[index] = now

	return true, skipped
}

func diagnosticCause(err error) string {
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, ErrHeartbeatWriteTimeout):
		return "heartbeat_write_timeout"
	case errors.Is(err, ErrHeartbeatTimeout):
		return "heartbeat_timeout"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case errors.Is(err, io.EOF):
		return "peer_eof"
	case errors.Is(err, net.ErrClosed):
		return "transport_closed"
	case errors.Is(err, ErrSessionClosed):
		return "session_closed"
	}

	var networkError net.Error

	if errors.As(err, &networkError) && networkError.Timeout() {
		return "network_timeout"
	}

	return "other_error"
}

type diagnosticEvent struct {
	slot       int
	event      string
	cause      string
	failures   uint64
	suppressed uint64
	uptimeMS   int64
	outageMS   int64
	dropped    uint64
}

var diagnosticQueue = make(chan diagnosticEvent, 64)

func init() {
	go func() {
		for event := range diagnosticQueue {
			log.Printf(
				"netbridge_mux slot=%d event=%s cause=%s failures=%d suppressed=%d uptime_ms=%d outage_ms=%d queue_dropped=%d",
				event.slot,
				event.event,
				event.cause,
				event.failures,
				event.suppressed,
				event.uptimeMS,
				event.outageMS,
				event.dropped,
			)
		}
	}()
}

func (d *slotDiagnostics) report(
	slot int,
	event string,
	err error,
	uptime time.Duration,
) {
	now := time.Now()

	allowed, skipped := d.allow(event, now)

	if !allowed {
		return
	}

	var outage time.Duration

	if !d.outageSince.IsZero() {
		outage = now.Sub(d.outageSince)
	}

	record := diagnosticEvent{
		slot:       slot,
		event:      event,
		cause:      diagnosticCause(err),
		failures:   d.failures,
		suppressed: skipped,
		uptimeMS:   uptime.Milliseconds(),
		outageMS:   outage.Milliseconds(),
	}

	// Diagnostics must never block reconnect workers.
	d.enqueue(diagnosticQueue, record)
}

func (d *slotDiagnostics) enqueue(
	queue chan<- diagnosticEvent,
	record diagnosticEvent,
) bool {
	record.dropped = d.dropped

	select {
	case queue <- record:
		d.dropped = 0
		return true
	default:
		d.dropped++
		return false
	}
}
