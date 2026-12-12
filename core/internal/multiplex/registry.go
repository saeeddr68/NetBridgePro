package multiplex

import (
	"errors"
	"sync"
)

var (
	ErrStreamLimit       = errors.New("stream capacity reached")
	ErrStreamExists      = errors.New("stream already exists")
	ErrInvalidStream     = errors.New("invalid stream ID")
	ErrRegistryClosed    = errors.New("stream registry closed")
	ErrStreamIDExhausted = errors.New("stream ID exhausted")
)

type StreamRegistry struct {
	remoteHighWater uint32
	mu              sync.Mutex
	streams         map[uint32]struct{}
	limit           int
	next            uint64
	closed          bool
}

func NewStreamRegistry(limit int) (*StreamRegistry, error) {
	if limit < 1 || limit > MaxStreamsPerSession {
		return nil, errors.New("invalid stream limit")
	}

	return &StreamRegistry{
		streams: make(map[uint32]struct{}),
		limit:   limit,
		next:    1,
	}, nil
}

func (r *StreamRegistry) Allocate() (uint32, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return 0, ErrRegistryClosed
	}

	if len(r.streams) >= r.limit {
		return 0, ErrStreamLimit
	}

	for r.next <= uint64(^uint32(0)) {
		id := uint32(r.next)
		r.next++

		if _, exists := r.streams[id]; exists {
			continue
		}

		r.streams[id] = struct{}{}
		return id, nil
	}

	return 0, ErrStreamIDExhausted
}

func (r *StreamRegistry) Register(id uint32) error {
	if id == 0 {
		return ErrInvalidStream
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return ErrRegistryClosed
	}

	if _, exists := r.streams[id]; exists {
		return ErrStreamExists
	}

	if len(r.streams) >= r.limit {
		return ErrStreamLimit
	}

	if id <= r.remoteHighWater {
		return ErrStreamExists
	}
	r.remoteHighWater = id
	r.streams[id] = struct{}{}
	return nil
}

func (r *StreamRegistry) Remove(id uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.streams[id]; !exists {
		return false
	}

	delete(r.streams, id)
	return true
}

func (r *StreamRegistry) Contains(id uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	_, exists := r.streams[id]
	return exists
}

func (r *StreamRegistry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.streams)
}

func (r *StreamRegistry) Available() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return 0
	}

	return r.limit - len(r.streams)
}

func (r *StreamRegistry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.closed = true
	clear(r.streams)
}
