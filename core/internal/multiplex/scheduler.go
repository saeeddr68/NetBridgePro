package multiplex

import (
	"errors"

	"netbridgepro/internal/protocol"
)

const (
	MaxQueuedFramesPerStream = 4
	MaxQueuedFrames          = 256
	MaxQueuedHeartbeatFrames = 8
	MaxHeartbeatBurst        = 4
)

var (
	ErrSchedulerFull   = errors.New("scheduler queue full")
	ErrSchedulerClosed = errors.New("scheduler closed")
)

type scheduledFrame struct {
	frame  protocol.Frame
	result chan error
}

// All methods must be serialized by the owner.
type frameScheduler struct {
	queues map[uint32][]scheduledFrame
	active []uint32
	total  int
	closed bool

	heartbeat []scheduledFrame
	burst     int
}

func newFrameScheduler() *frameScheduler {
	return &frameScheduler{
		queues: make(map[uint32][]scheduledFrame),
		active: make([]uint32, 0, MaxStreamsPerSession+1),
		heartbeat: make(
			[]scheduledFrame, 0,
			MaxQueuedHeartbeatFrames,
		),
	}
}

func (s *frameScheduler) enqueue(
	item scheduledFrame,
) error {
	if s.closed {
		return ErrSchedulerClosed
	}

	if err := item.frame.Validate(); err != nil {
		return err
	}

	if item.result == nil {
		return errors.New("result channel required")
	}

	if item.frame.Type == protocol.TypePing ||
		item.frame.Type == protocol.TypePong {

		if len(s.heartbeat) >= MaxQueuedHeartbeatFrames {
			return ErrSchedulerFull
		}

		s.heartbeat = append(s.heartbeat, item)
		return nil
	}

	id := item.frame.StreamID
	queue := s.queues[id]

	if s.total >= MaxQueuedFrames ||
		len(queue) >= MaxQueuedFramesPerStream {
		return ErrSchedulerFull
	}

	if len(queue) == 0 {
		if len(s.active) >= MaxStreamsPerSession+1 {
			return ErrSchedulerFull
		}

		s.active = append(s.active, id)
	}

	s.queues[id] = append(queue, item)
	s.total++

	return nil
}

func (s *frameScheduler) next() (
	scheduledFrame, bool,
) {
	if s.closed {
		return scheduledFrame{}, false
	}

	if len(s.heartbeat) > 0 &&
		(s.total == 0 || s.burst < MaxHeartbeatBurst) {

		item := s.heartbeat[0]

		copy(s.heartbeat, s.heartbeat[1:])

		last := len(s.heartbeat) - 1
		s.heartbeat[last] = scheduledFrame{}
		s.heartbeat = s.heartbeat[:last]

		if s.burst < MaxHeartbeatBurst {
			s.burst++
		}

		return item, true
	}

	if s.total == 0 {
		return scheduledFrame{}, false
	}

	s.burst = 0

	id := s.active[0]
	queue := s.queues[id]

	item := queue[0]
	queue[0] = scheduledFrame{}
	queue = queue[1:]

	s.total--

	if len(queue) == 0 {
		delete(s.queues, id)

		copy(s.active, s.active[1:])
		s.active = s.active[:len(s.active)-1]
	} else {
		s.queues[id] = queue

		copy(s.active, s.active[1:])
		s.active[len(s.active)-1] = id
	}

	return item, true
}

func (s *frameScheduler) count() int {
	return s.total + len(s.heartbeat)
}

func (s *frameScheduler) close() []scheduledFrame {
	if s.closed {
		return nil
	}

	s.closed = true

	pending := make([]scheduledFrame, 0, s.count())

	pending = append(pending, s.heartbeat...)

	for _, queue := range s.queues {
		pending = append(pending, queue...)
	}

	clear(s.queues)

	s.active = nil
	s.heartbeat = nil
	s.total = 0
	s.burst = 0

	return pending
}
