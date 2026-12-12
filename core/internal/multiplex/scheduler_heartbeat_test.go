package multiplex

import (
	"errors"
	"testing"

	"netbridgepro/internal/protocol"
)

func heartbeatTestFrame(
	kind protocol.FrameType,
	sequence byte,
) scheduledFrame {
	payload := make([]byte, 8)
	payload[7] = sequence

	return scheduledFrame{
		frame: protocol.Frame{
			Type:     kind,
			StreamID: 0,
			Payload:  payload,
		},
		result: make(chan error, 1),
	}
}

func fillHeartbeatTestData(
	t *testing.T,
	s *frameScheduler,
) {
	t.Helper()

	for i := 0; i < MaxQueuedFrames; i++ {
		id := uint32(i%MaxStreamsPerSession + 1)

		if err := s.enqueue(
			schedulerTestFrame(id, byte(i)),
		); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSchedulerHeartbeatReservedCapacity(t *testing.T) {
	s := newFrameScheduler()

	fillHeartbeatTestData(t, s)

	if err := s.enqueue(
		schedulerTestFrame(1, 0),
	); !errors.Is(err, ErrSchedulerFull) {
		t.Fatalf("data queue not saturated: %v", err)
	}

	for i := 0; i < MaxQueuedHeartbeatFrames; i++ {
		kind := protocol.TypePing

		if i%2 == 1 {
			kind = protocol.TypePong
		}

		if err := s.enqueue(
			heartbeatTestFrame(kind, byte(i)),
		); err != nil {
			t.Fatal("heartbeat blocked by data queue:", err)
		}
	}

	expected := MaxQueuedFrames +
		MaxQueuedHeartbeatFrames

	if s.count() != expected {
		t.Fatal("incorrect combined queue size")
	}

	if err := s.enqueue(
		heartbeatTestFrame(protocol.TypePing, 99),
	); !errors.Is(err, ErrSchedulerFull) {
		t.Fatalf("heartbeat limit violated: %v", err)
	}

	t.Logf("Data queue saturated: %d", MaxQueuedFrames)
	t.Logf("Reserved heartbeat frames: %d",
		MaxQueuedHeartbeatFrames)
	t.Log("Independent queue capacity verified")
}

func TestSchedulerHeartbeatPriorityAndFairness(t *testing.T) {
	s := newFrameScheduler()

	fillHeartbeatTestData(t, s)

	for i := 0; i < MaxQueuedHeartbeatFrames; i++ {
		if err := s.enqueue(
			heartbeatTestFrame(protocol.TypePing, byte(i)),
		); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < MaxQueuedHeartbeatFrames; i++ {
		if i > 0 && i%MaxHeartbeatBurst == 0 {
			item, ok := s.next()

			if !ok || item.frame.Type != protocol.TypeData {
				t.Fatal("data starvation detected")
			}
		}

		item, ok := s.next()

		if !ok || item.frame.Type != protocol.TypePing {
			t.Fatal("heartbeat priority violated")
		}

		if item.frame.Payload[7] != byte(i) {
			t.Fatal("heartbeat FIFO ordering violated")
		}
	}

	item, ok := s.next()

	if !ok || item.frame.Type != protocol.TypeData {
		t.Fatal("data scheduling did not resume")
	}

	t.Log("Heartbeat priority verified")
	t.Logf("Maximum consecutive heartbeat frames: %d",
		MaxHeartbeatBurst)
	t.Log("Data starvation prevented")
}

func TestSchedulerHeartbeatShutdown(t *testing.T) {
	s := newFrameScheduler()

	fillHeartbeatTestData(t, s)

	for i := 0; i < MaxQueuedHeartbeatFrames; i++ {
		if err := s.enqueue(
			heartbeatTestFrame(protocol.TypePong, byte(i)),
		); err != nil {
			t.Fatal(err)
		}
	}

	pending := s.close()

	dataCount := 0
	heartbeatCount := 0

	for _, item := range pending {
		switch item.frame.Type {
		case protocol.TypeData:
			dataCount++
		case protocol.TypePing, protocol.TypePong:
			heartbeatCount++
		default:
			t.Fatal("unexpected frame type")
		}
	}

	if dataCount != MaxQueuedFrames ||
		heartbeatCount != MaxQueuedHeartbeatFrames {
		t.Fatal("pending frames lost during shutdown")
	}

	if s.count() != 0 {
		t.Fatal("queue resources retained")
	}

	if _, ok := s.next(); ok {
		t.Fatal("closed scheduler returned a frame")
	}

	if err := s.enqueue(
		heartbeatTestFrame(protocol.TypePing, 0),
	); !errors.Is(err, ErrSchedulerClosed) {
		t.Fatalf("unexpected result: %v", err)
	}

	t.Logf("Released data frames: %d", dataCount)
	t.Logf("Released heartbeat frames: %d", heartbeatCount)
	t.Log("Both queues released successfully")
}
