package multiplex

import (
	"bytes"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"netbridgepro/internal/protocol"
)

const (
	HeartbeatInterval  = 10 * time.Second
	HeartbeatTimeout   = 5 * time.Second
	HeartbeatMaxMisses = 2
	HeartbeatTokenSize = 8
)

var (
	ErrHeartbeatPending = errors.New("heartbeat already pending")
	ErrHeartbeatTimeout = errors.New("heartbeat timeout")
	ErrInvalidHeartbeat = errors.New("invalid heartbeat frame")
)

type HeartbeatStatus struct {
	Pending  bool
	Misses   int
	RTT      time.Duration
	LastPong time.Time
	Sent     uint64
	Received uint64
	Healthy  bool
}

type Heartbeat struct {
	mu sync.Mutex

	token   [HeartbeatTokenSize]byte
	pending bool
	started time.Time
	sentAt  time.Time

	misses   int
	rtt      time.Duration
	lastPong time.Time
	sent     uint64
	received uint64
	failed   bool
}

func NewHeartbeat() *Heartbeat {
	return &Heartbeat{}
}

func (h *Heartbeat) Begin() (protocol.Frame, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.failed {
		return protocol.Frame{}, ErrHeartbeatTimeout
	}

	if h.pending {
		return protocol.Frame{}, ErrHeartbeatPending
	}

	if _, err := rand.Read(h.token[:]); err != nil {
		return protocol.Frame{}, err
	}

	h.pending = true
	h.started = time.Now()
	h.sentAt = time.Time{}
	h.sent++

	payload := append([]byte(nil), h.token[:]...)

	return protocol.Frame{
		Type:     protocol.TypePing,
		StreamID: 0,
		Payload:  payload,
	}, nil
}

// MarkSent starts the response timeout after the
// writer confirms successful frame transmission.
// An early Pong may already have completed the probe.
func (h *Heartbeat) MarkSent(
	frame protocol.Frame,
) error {
	if err := validateHeartbeat(
		frame, protocol.TypePing,
	); err != nil {
		return err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.failed {
		return ErrHeartbeatTimeout
	}

	if h.pending &&
		bytes.Equal(frame.Payload, h.token[:]) &&
		h.sentAt.IsZero() {

		h.sentAt = time.Now()
	}

	return nil
}

func validateHeartbeat(
	frame protocol.Frame,
	kind protocol.FrameType,
) error {
	if err := frame.Validate(); err != nil {
		return err
	}

	if frame.Type != kind ||
		frame.StreamID != 0 ||
		len(frame.Payload) != HeartbeatTokenSize {
		return ErrInvalidHeartbeat
	}

	return nil
}

func HeartbeatReply(
	ping protocol.Frame,
) (protocol.Frame, error) {
	if err := validateHeartbeat(
		ping, protocol.TypePing,
	); err != nil {
		return protocol.Frame{}, err
	}

	return protocol.Frame{
		Type:     protocol.TypePong,
		StreamID: 0,
		Payload:  append([]byte(nil), ping.Payload...),
	}, nil
}

// HandlePong ignores stale or unmatched replies.
func (h *Heartbeat) HandlePong(
	pong protocol.Frame,
) (bool, error) {
	if err := validateHeartbeat(
		pong, protocol.TypePong,
	); err != nil {
		return false, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.failed || !h.pending ||
		!bytes.Equal(pong.Payload, h.token[:]) {
		return false, nil
	}

	now := time.Now()

	h.rtt = now.Sub(h.started)
	h.lastPong = now
	h.pending = false
	h.misses = 0
	h.received++

	return true, nil
}

// Check evaluates a transmitted probe.
// Queue and transport write stalls must be handled
// separately by the engine.
func (h *Heartbeat) Check(
	now time.Time,
) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.failed {
		return ErrHeartbeatTimeout
	}

	if !h.pending || h.sentAt.IsZero() {
		return nil
	}

	if now.Sub(h.sentAt) < HeartbeatTimeout {
		return nil
	}

	h.pending = false
	h.misses++

	if h.misses >= HeartbeatMaxMisses {
		h.failed = true
		return ErrHeartbeatTimeout
	}

	return nil
}

func (h *Heartbeat) Status() HeartbeatStatus {
	h.mu.Lock()
	defer h.mu.Unlock()

	return HeartbeatStatus{
		Pending:  h.pending,
		Misses:   h.misses,
		RTT:      h.rtt,
		LastPong: h.lastPong,
		Sent:     h.sent,
		Received: h.received,
		Healthy:  !h.failed,
	}
}
