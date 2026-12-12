package multiplex

import (
	"context"
	"errors"
	"io"
	"sync"
)

var (
	ErrBufferFull    = errors.New("stream buffer full")
	ErrBufferClosed  = errors.New("stream buffer closed")
	ErrInvalidBuffer = errors.New("invalid buffer size")
)

type StreamBuffer struct {
	mu       sync.Mutex
	data     []byte
	capacity int
	head     int
	size     int
	changed  chan struct{}
	finished bool
	closed   bool
}

func NewStreamBuffer(capacity int) (*StreamBuffer, error) {
	if capacity < 1 || capacity > InitialStreamWindow {
		return nil, ErrInvalidBuffer
	}

	return &StreamBuffer{
		capacity: capacity,
	}, nil
}

func (b *StreamBuffer) notify() {
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

// waitLocked requires b.mu to be held.
func (b *StreamBuffer) waitLocked() <-chan struct{} {
	if b.changed == nil {
		b.changed = make(chan struct{})
	}
	return b.changed
}

// ensureCapacity requires b.mu to be held.
// Logical capacity is independent of allocated storage.
func (b *StreamBuffer) ensureCapacity(required int) {
	if required <= len(b.data) {
		return
	}

	next := len(b.data)
	if next == 0 {
		next = min(MaxDataFrameSize, b.capacity)
	}

	for next < required {
		next = min(next*2, b.capacity)
	}

	data := make([]byte, next)

	if b.size > 0 {
		n := copy(data[:b.size], b.data[b.head:])
		copy(data[n:b.size], b.data[:b.size-n])
	}

	b.data = data
	b.head = 0
}

func (b *StreamBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed || b.finished {
		return 0, ErrBufferClosed
	}

	if len(p) == 0 {
		return 0, nil
	}

	if len(p) > b.capacity-b.size {
		return 0, ErrBufferFull
	}

	b.ensureCapacity(b.size + len(p))

	tail := (b.head + b.size) % len(b.data)

	n := copy(b.data[tail:], p)
	copy(b.data, p[n:])

	b.size += len(p)
	b.notify()

	return len(p), nil
}

func (b *StreamBuffer) Read(
	ctx context.Context,
	p []byte,
) (int, error) {
	if ctx == nil {
		return 0, errors.New("context required")
	}

	if len(p) == 0 {
		return 0, nil
	}

	for {
		b.mu.Lock()

		if b.closed {
			b.mu.Unlock()
			return 0, ErrBufferClosed
		}

		if err := ctx.Err(); err != nil {
			b.mu.Unlock()
			return 0, err
		}

		if b.size > 0 {
			count := min(len(p), b.size)

			n := copy(p[:count], b.data[b.head:])
			copy(p[n:count], b.data[:count-n])

			b.head = (b.head + count) % len(b.data)
			b.size -= count

			if b.size == 0 && b.finished {
				b.data = nil
				b.head = 0
			}

			b.mu.Unlock()
			return count, nil
		}

		if b.finished {
			b.mu.Unlock()
			return 0, io.EOF
		}

		changed := b.waitLocked()
		b.mu.Unlock()

		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-changed:
		}
	}
}

func (b *StreamBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.size
}

func (b *StreamBuffer) Finish() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed || b.finished {
		return
	}

	b.finished = true

	if b.size == 0 {
		b.data = nil
		b.head = 0
	}

	b.notify()
}

func (b *StreamBuffer) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return
	}

	b.closed = true
	b.data = nil
	b.size = 0
	b.head = 0

	b.notify()
}
