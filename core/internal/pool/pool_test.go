package pool

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

func newPool(t *testing.T, capacity int) *Pool {
	t.Helper()

	p, err := New(capacity)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)
	return p
}

func TestInvalidCapacity(t *testing.T) {
	for _, n := range []int{-1, 0, MaxCapacity + 1} {
		if _, err := New(n); err == nil {
			t.Fatal("invalid capacity accepted")
		}
	}
}

func TestAddAcquire(t *testing.T) {
	p := newPool(t, 2)

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	if err := p.Add(a); err != nil {
		t.Fatal(err)
	}

	if p.Count() != 1 || p.Capacity() != 2 {
		t.Fatal("invalid pool state")
	}

	conn, err := p.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if conn != a || p.Count() != 0 {
		t.Fatal("incorrect acquired connection")
	}
}

func TestCapacity(t *testing.T) {
	p := newPool(t, 1)

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	c, d := net.Pipe()
	defer c.Close()
	defer d.Close()

	if err := p.Add(a); err != nil {
		t.Fatal(err)
	}

	if err := p.Add(c); !errors.Is(err, ErrFull) {
		t.Fatal("capacity limit not enforced")
	}

	if err := p.Add(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("nil connection accepted")
	}
}

func TestAcquireTimeout(t *testing.T) {
	p := newPool(t, 1)

	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Millisecond,
	)
	defer cancel()

	_, err := p.Acquire(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("timeout not enforced")
	}

	if _, err := p.Acquire(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("nil context accepted")
	}
}

func TestWaitingAcquire(t *testing.T) {
	p := newPool(t, 1)

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		conn, err := p.Acquire(ctx)
		if err == nil {
			conn.Close()
		}
		done <- err
	}()

	if err := p.Add(a); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("waiter did not acquire connection")
	}
}

func TestClose(t *testing.T) {
	p := newPool(t, 1)

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	if err := p.Add(a); err != nil {
		t.Fatal(err)
	}

	p.Close()
	p.Close()

	if p.Count() != 0 {
		t.Fatal("idle connection retained")
	}

	b.SetReadDeadline(time.Now().Add(time.Second))

	if _, err := b.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection not closed")
	}

	if err := p.Add(a); !errors.Is(err, ErrClosed) {
		t.Fatal("closed pool accepted connection")
	}

	if _, err := p.Acquire(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatal("closed pool allowed acquisition")
	}
}

func TestCloseWakesWaiters(t *testing.T) {
	p := newPool(t, 1)

	const count = 64

	results := make(chan error, count)

	for i := 0; i < count; i++ {
		go func() {
			_, err := p.Acquire(context.Background())
			results <- err
		}()
	}

	p.Close()

	timeout := time.After(3 * time.Second)

	for i := 0; i < count; i++ {
		select {
		case err := <-results:
			if !errors.Is(err, ErrClosed) {
				t.Fatal(err)
			}
		case <-timeout:
			t.Fatal("waiter remained blocked")
		}
	}
}

func TestConcurrentAcquire(t *testing.T) {
	const count = 64

	p := newPool(t, count)

	for i := 0; i < count; i++ {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()

		if err := p.Add(a); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 3*time.Second,
	)
	defer cancel()

	var wg sync.WaitGroup

	results := make(chan net.Conn, count)
	failures := make(chan error, count)

	for i := 0; i < count; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			conn, err := p.Acquire(ctx)
			if err != nil {
				failures <- err
				return
			}

			results <- conn
		}()
	}

	wg.Wait()
	close(results)
	close(failures)

	for err := range failures {
		t.Fatal(err)
	}

	seen := make(map[net.Conn]bool)

	for conn := range results {
		if seen[conn] {
			t.Fatal("duplicate acquisition")
		}

		seen[conn] = true
		conn.Close()
	}

	if len(seen) != count || p.Count() != 0 {
		t.Fatal("incorrect concurrent acquisition")
	}
}
