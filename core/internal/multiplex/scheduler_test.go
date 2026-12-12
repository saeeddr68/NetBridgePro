package multiplex

import (
	"errors"
	"testing"

	"netbridgepro/internal/protocol"
)

func schedulerTestFrame(
	id uint32,
	sequence byte,
) scheduledFrame {
	return scheduledFrame{
		frame: protocol.Frame{
			Type:     protocol.TypeData,
			StreamID: id,
			Payload:  []byte{sequence},
		},
		result: make(chan error, 1),
	}
}

func TestSchedulerRoundRobin(t *testing.T) {
	s := newFrameScheduler()

	for id := uint32(1); id <= 3; id++ {
		for seq := byte(0); seq < 4; seq++ {
			if err := s.enqueue(
				schedulerTestFrame(id, seq),
			); err != nil {
				t.Fatal(err)
			}
		}
	}

	for seq := byte(0); seq < 4; seq++ {
		for id := uint32(1); id <= 3; id++ {
			item, ok := s.next()

			if !ok {
				t.Fatal("missing scheduled frame")
			}

			if item.frame.StreamID != id {
				t.Fatalf(
					"unfair scheduling: got=%d want=%d",
					item.frame.StreamID, id,
				)
			}

			if item.frame.Payload[0] != seq {
				t.Fatal("stream FIFO ordering violated")
			}
		}
	}

	if s.count() != 0 {
		t.Fatal("scheduler retained frames")
	}

	if _, ok := s.next(); ok {
		t.Fatal("empty scheduler returned a frame")
	}

	t.Log("Round robin and per-stream FIFO verified")
}

func TestSchedulerLateArrival(t *testing.T) {
	s := newFrameScheduler()

	for seq := byte(0); seq < 4; seq++ {
		if err := s.enqueue(
			schedulerTestFrame(1, seq),
		); err != nil {
			t.Fatal(err)
		}
	}

	first, ok := s.next()
	if !ok || first.frame.StreamID != 1 {
		t.Fatal("incorrect first frame")
	}

	if err := s.enqueue(
		schedulerTestFrame(2, 0),
	); err != nil {
		t.Fatal(err)
	}

	expected := []uint32{1, 2, 1, 1}

	for _, id := range expected {
		item, ok := s.next()

		if !ok || item.frame.StreamID != id {
			t.Fatalf("expected stream %d", id)
		}
	}

	if s.count() != 0 {
		t.Fatal("unexpected pending frames")
	}

	t.Log("Late-arriving stream received a turn")
}

func TestSchedulerPerStreamLimit(t *testing.T) {
	s := newFrameScheduler()

	for i := 0; i < MaxQueuedFramesPerStream; i++ {
		if err := s.enqueue(
			schedulerTestFrame(1, byte(i)),
		); err != nil {
			t.Fatal(err)
		}
	}

	err := s.enqueue(
		schedulerTestFrame(1, 99),
	)

	if !errors.Is(err, ErrSchedulerFull) {
		t.Fatalf("unexpected result: %v", err)
	}

	if _, ok := s.next(); !ok {
		t.Fatal("missing queued frame")
	}

	if err := s.enqueue(
		schedulerTestFrame(1, 100),
	); err != nil {
		t.Fatal("capacity not restored:", err)
	}

	t.Log("Per-stream queue limit verified")
}

func TestSchedulerGlobalLimit(t *testing.T) {
	s := newFrameScheduler()

	for i := 0; i < MaxQueuedFrames; i++ {
		id := uint32(i%MaxStreamsPerSession + 1)

		if err := s.enqueue(
			schedulerTestFrame(id, byte(i)),
		); err != nil {
			t.Fatal(err)
		}
	}

	if s.count() != MaxQueuedFrames {
		t.Fatal("incorrect global queue size")
	}

	if err := s.enqueue(
		schedulerTestFrame(1, 99),
	); !errors.Is(err, ErrSchedulerFull) {
		t.Fatalf("unexpected result: %v", err)
	}

	if _, ok := s.next(); !ok {
		t.Fatal("missing queued frame")
	}

	if err := s.enqueue(
		schedulerTestFrame(1, 100),
	); err != nil {
		t.Fatal("global capacity not restored:", err)
	}

	t.Logf("Global queue limit verified: %d frames",
		MaxQueuedFrames)
}

func TestSchedulerShutdown(t *testing.T) {
	s := newFrameScheduler()

	const pendingCount = 128

	for id := uint32(1); id <= pendingCount; id++ {
		if err := s.enqueue(
			schedulerTestFrame(id, 0),
		); err != nil {
			t.Fatal(err)
		}
	}

	pending := s.close()

	if len(pending) != pendingCount {
		t.Fatal("pending requests lost")
	}

	seen := make(map[uint32]bool)

	for _, item := range pending {
		id := item.frame.StreamID

		if seen[id] {
			t.Fatal("duplicate pending request")
		}

		seen[id] = true
	}

	if s.count() != 0 {
		t.Fatal("queue not released")
	}

	if len(s.close()) != 0 {
		t.Fatal("shutdown is not idempotent")
	}

	if _, ok := s.next(); ok {
		t.Fatal("closed scheduler returned a frame")
	}

	if err := s.enqueue(
		schedulerTestFrame(1, 0),
	); !errors.Is(err, ErrSchedulerClosed) {
		t.Fatalf("unexpected result: %v", err)
	}

	t.Log("All pending requests recovered on shutdown")
}
