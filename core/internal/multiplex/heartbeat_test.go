package multiplex

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func beginTestHeartbeat(
	t *testing.T,
	h *Heartbeat,
) protocol.Frame {
	t.Helper()

	ping, err := h.Begin()
	if err != nil {
		t.Fatal(err)
	}

	if err := h.MarkSent(ping); err != nil {
		t.Fatal(err)
	}

	return ping
}

func replyTestHeartbeat(
	t *testing.T,
	h *Heartbeat,
	ping protocol.Frame,
) {
	t.Helper()

	pong, err := HeartbeatReply(ping)
	if err != nil {
		t.Fatal(err)
	}

	accepted, err := h.HandlePong(pong)
	if err != nil || !accepted {
		t.Fatalf("valid pong rejected: %v", err)
	}
}

func TestHeartbeatRoundTrip(t *testing.T) {
	h := NewHeartbeat()

	ping := beginTestHeartbeat(t, h)

	if ping.Type != protocol.TypePing ||
		ping.StreamID != 0 ||
		len(ping.Payload) != HeartbeatTokenSize {
		t.Fatal("invalid ping generated")
	}

	if _, err := h.Begin(); !errors.Is(
		err, ErrHeartbeatPending,
	) {
		t.Fatalf("duplicate probe accepted: %v", err)
	}

	replyTestHeartbeat(t, h, ping)

	status := h.Status()

	if status.Pending ||
		!status.Healthy ||
		status.Misses != 0 ||
		status.Sent != 1 ||
		status.Received != 1 ||
		status.LastPong.IsZero() ||
		status.RTT < 0 {
		t.Fatalf("invalid heartbeat status: %+v", status)
	}

	next := beginTestHeartbeat(t, h)

	if bytes.Equal(ping.Payload, next.Payload) {
		t.Fatal("heartbeat token reused")
	}

	replyTestHeartbeat(t, h, next)

	t.Log("Ping/Pong token matching verified")
	t.Logf("Measured RTT: %v", h.Status().RTT)
	t.Log("Unique probe tokens verified")
}

func TestHeartbeatInvalidAndStaleReplies(t *testing.T) {
	h := NewHeartbeat()

	ping := beginTestHeartbeat(t, h)

	pong, err := HeartbeatReply(ping)
	if err != nil {
		t.Fatal(err)
	}

	wrong := pong
	wrong.Payload = append([]byte(nil), pong.Payload...)
	wrong.Payload[0] ^= 0xff

	accepted, err := h.HandlePong(wrong)
	if err != nil || accepted {
		t.Fatal("unmatched token accepted")
	}

	if !h.Status().Pending {
		t.Fatal("invalid reply cleared pending probe")
	}

	malformed := pong
	malformed.Payload = []byte{1, 2, 3}

	if _, err := h.HandlePong(malformed); !errors.Is(
		err, ErrInvalidHeartbeat,
	) {
		t.Fatalf("malformed pong accepted: %v", err)
	}

	if _, err := HeartbeatReply(pong); !errors.Is(
		err, ErrInvalidHeartbeat,
	) {
		t.Fatalf("invalid ping accepted: %v", err)
	}

	accepted, err = h.HandlePong(pong)
	if err != nil || !accepted {
		t.Fatal("valid reply rejected")
	}

	accepted, err = h.HandlePong(pong)
	if err != nil || accepted {
		t.Fatal("duplicate pong accepted")
	}

	next := beginTestHeartbeat(t, h)

	accepted, err = h.HandlePong(pong)
	if err != nil || accepted {
		t.Fatal("stale pong accepted")
	}

	replyTestHeartbeat(t, h, next)

	if h.Status().Received != 2 {
		t.Fatal("incorrect received counter")
	}

	t.Log("Malformed, unmatched, duplicate and stale replies rejected")
}

func TestHeartbeatTimeoutAfterTransmission(t *testing.T) {
	h := NewHeartbeat()

	ping, err := h.Begin()
	if err != nil {
		t.Fatal(err)
	}

	// A queued probe must not count as a missed Pong.
	if err := h.Check(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	if h.Status().Misses != 0 ||
		!h.Status().Pending {
		t.Fatal("queued probe timed out prematurely")
	}

	if err := h.MarkSent(ping); err != nil {
		t.Fatal(err)
	}

	h.mu.Lock()
	sentAt := h.sentAt
	h.mu.Unlock()

	if err := h.Check(
		sentAt.Add(HeartbeatTimeout - time.Nanosecond),
	); err != nil {
		t.Fatal(err)
	}

	if h.Status().Misses != 0 {
		t.Fatal("probe timed out prematurely")
	}

	if err := h.Check(
		sentAt.Add(HeartbeatTimeout),
	); err != nil {
		t.Fatal(err)
	}

	status := h.Status()

	if status.Misses != 1 ||
		status.Pending ||
		!status.Healthy {
		t.Fatalf("incorrect timeout state: %+v", status)
	}

	if err := h.Check(
		sentAt.Add(time.Hour),
	); err != nil {
		t.Fatal(err)
	}

	if h.Status().Misses != 1 {
		t.Fatal("same timeout counted twice")
	}

	t.Log("Response timeout starts after transmission")
	t.Log("First missed response recorded exactly once")
}

func TestHeartbeatFailureThreshold(t *testing.T) {
	h := NewHeartbeat()

	for i := 1; i <= HeartbeatMaxMisses; i++ {
		beginTestHeartbeat(t, h)

		h.mu.Lock()
		sentAt := h.sentAt
		h.mu.Unlock()

		err := h.Check(sentAt.Add(HeartbeatTimeout))

		if i < HeartbeatMaxMisses {
			if err != nil || !h.Status().Healthy {
				t.Fatal("session failed prematurely")
			}
		} else {
			if !errors.Is(err, ErrHeartbeatTimeout) {
				t.Fatalf("failure not detected: %v", err)
			}
		}
	}

	status := h.Status()

	if status.Healthy ||
		status.Pending ||
		status.Misses != HeartbeatMaxMisses {
		t.Fatalf("invalid failure state: %+v", status)
	}

	if _, err := h.Begin(); !errors.Is(
		err, ErrHeartbeatTimeout,
	) {
		t.Fatal("failed heartbeat accepted new probe")
	}

	t.Logf("Unhealthy session detected after %d misses",
		HeartbeatMaxMisses)
}

func TestHeartbeatRecovery(t *testing.T) {
	h := NewHeartbeat()

	beginTestHeartbeat(t, h)

	h.mu.Lock()
	sentAt := h.sentAt
	h.mu.Unlock()

	if err := h.Check(
		sentAt.Add(HeartbeatTimeout),
	); err != nil {
		t.Fatal(err)
	}

	if h.Status().Misses != 1 {
		t.Fatal("expected one missed response")
	}

	ping := beginTestHeartbeat(t, h)
	replyTestHeartbeat(t, h, ping)

	status := h.Status()

	if status.Misses != 0 ||
		!status.Healthy ||
		status.Pending {
		t.Fatalf("heartbeat did not recover: %+v", status)
	}

	t.Log("Valid Pong resets consecutive misses")
}

func TestHeartbeatEarlyPong(t *testing.T) {
	h := NewHeartbeat()

	ping, err := h.Begin()
	if err != nil {
		t.Fatal(err)
	}

	// A reply may arrive before the writer reports success.
	replyTestHeartbeat(t, h, ping)

	if err := h.MarkSent(ping); err != nil {
		t.Fatal(err)
	}

	if err := h.Check(
		time.Now().Add(time.Hour),
	); err != nil {
		t.Fatal(err)
	}

	status := h.Status()

	if status.Pending ||
		status.Misses != 0 ||
		status.Received != 1 ||
		!status.Healthy {
		t.Fatalf("early reply mishandled: %+v", status)
	}

	t.Log("Early Pong handled without false timeout")
}
