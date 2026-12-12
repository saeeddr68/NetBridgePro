package multiplex

import (
	"context"
	"errors"
	"sync"
)

var (
	ErrWindowClosed   = errors.New("flow window closed")
	ErrWindowOverflow = errors.New("flow window overflow")
	ErrInvalidCredit  = errors.New("invalid flow credit")
)

type FlowWindow struct {
	mu        sync.Mutex
	capacity  uint32
	available uint32
	changed   chan struct{}
	closed    bool
}

func NewFlowWindow(capacity uint32) (*FlowWindow, error) {
	if capacity == 0 || capacity > InitialStreamWindow {
		return nil, ErrInvalidCredit
	}

	return &FlowWindow{
		capacity:  capacity,
		available: capacity,
	}, nil
}

func (w *FlowWindow) notify() {
	if w.changed != nil {
		close(w.changed)
		w.changed = nil
	}
}

// waitLocked requires w.mu to be held.
func (w *FlowWindow) waitLocked() <-chan struct{} {
	if w.changed == nil {
		w.changed = make(chan struct{})
	}
	return w.changed
}

func (w *FlowWindow) Acquire(
	ctx context.Context,
	size uint32,
) error {
	if ctx == nil || size == 0 ||
		size > w.capacity {
		return ErrInvalidCredit
	}

	for {
		w.mu.Lock()

		if w.closed {
			w.mu.Unlock()
			return ErrWindowClosed
		}

		if err := ctx.Err(); err != nil {
			w.mu.Unlock()
			return err
		}

		if w.available >= size {
			w.available -= size
			w.mu.Unlock()
			return nil
		}

		changed := w.waitLocked()
		w.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (w *FlowWindow) TryAcquire(size uint32) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed || size == 0 ||
		size > w.available {
		return false
	}

	w.available -= size
	return true
}

func (w *FlowWindow) Release(size uint32) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return ErrWindowClosed
	}

	if size == 0 {
		return ErrInvalidCredit
	}

	if size > w.capacity-w.available {
		return ErrWindowOverflow
	}

	w.available += size
	w.notify()
	return nil
}

func (w *FlowWindow) Available() uint32 {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.available
}

func (w *FlowWindow) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.closed {
		w.closed = true
		w.notify()
	}
}
