package pool

import (
	"context"
	"errors"
	"net"
	"sync"
)

const (
	DefaultCapacity = 32
	MaxCapacity     = 64
)

var (
	ErrClosed  = errors.New("pool closed")
	ErrFull    = errors.New("pool full")
	ErrInvalid = errors.New("invalid pool parameter")
)

type Pool struct {
	mu       sync.Mutex
	capacity int
	closed   bool
	idle     []net.Conn
	changed  chan struct{}
}

func New(capacity int) (*Pool, error) {
	if capacity < 1 || capacity > MaxCapacity {
		return nil, ErrInvalid
	}

	return &Pool{
		capacity: capacity,
		idle:     make([]net.Conn, 0, capacity),
		changed:  make(chan struct{}),
	}, nil
}

func (p *Pool) notify() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// Add transfers ownership only on success.
func (p *Pool) Add(conn net.Conn) error {
	if conn == nil {
		return ErrInvalid
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return ErrClosed
	}

	if len(p.idle) >= p.capacity {
		return ErrFull
	}

	p.idle = append(p.idle, conn)
	p.notify()

	return nil
}

// Acquire transfers ownership to the caller.
func (p *Pool) Acquire(ctx context.Context) (net.Conn, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}

	for {
		p.mu.Lock()

		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return nil, err
		}

		if p.closed {
			p.mu.Unlock()
			return nil, ErrClosed
		}

		if len(p.idle) > 0 {
			conn := p.idle[0]

			copy(p.idle, p.idle[1:])

			last := len(p.idle) - 1
			p.idle[last] = nil
			p.idle = p.idle[:last]

			p.mu.Unlock()
			return conn, nil
		}

		changed := p.changed
		p.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, ctx.Err()

		case <-changed:
		}
	}
}

func (p *Pool) Count() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.idle)
}

func (p *Pool) Capacity() int {
	return p.capacity
}

// Close releases idle connections and wakes waiters.
// Acquired connections belong to their callers.
func (p *Pool) Close() {
	p.mu.Lock()

	if p.closed {
		p.mu.Unlock()
		return
	}

	p.closed = true
	connections := p.idle
	p.idle = nil
	p.notify()

	p.mu.Unlock()

	for _, conn := range connections {
		conn.Close()
	}
}
