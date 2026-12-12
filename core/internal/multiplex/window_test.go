package multiplex

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWindowCapacity(t *testing.T) {
	w, err := NewFlowWindow(InitialStreamWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if !w.TryAcquire(InitialStreamWindow) {
		t.Fatal("initial credit unavailable")
	}

	if w.TryAcquire(1) {
		t.Fatal("window exceeded")
	}

	if err := w.Release(1024); err != nil {
		t.Fatal(err)
	}

	if w.Available() != 1024 {
		t.Fatal("incorrect credit")
	}

	if err := w.Release(InitialStreamWindow); err != ErrWindowOverflow {
		t.Fatal("overflow accepted")
	}
}

func TestWindowCancellation(t *testing.T) {
	w, err := NewFlowWindow(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	w.TryAcquire(1024)

	ctx, cancel := context.WithTimeout(
		context.Background(), 20*time.Millisecond,
	)
	defer cancel()

	err = w.Acquire(ctx, 1)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWindowResume(t *testing.T) {
	w, err := NewFlowWindow(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	w.TryAcquire(1024)

	ctx, cancel := context.WithTimeout(
		context.Background(), time.Second,
	)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		result <- w.Acquire(ctx, 512)
	}()

	if err := w.Release(512); err != nil {
		t.Fatal(err)
	}

	if err := <-result; err != nil {
		t.Fatal(err)
	}

	if w.Available() != 0 {
		t.Fatal("incorrect remaining credit")
	}
}

func TestWindowConcurrent(t *testing.T) {
	w, err := NewFlowWindow(128)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	var wg sync.WaitGroup
	var accepted atomic.Int32

	for i := 0; i < 512; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if w.TryAcquire(1) {
				accepted.Add(1)
			}
		}()
	}

	wg.Wait()

	if accepted.Load() != 128 ||
		w.Available() != 0 {
		t.Fatal("concurrent credit violation")
	}
}

func TestWindowShutdown(t *testing.T) {
	w, err := NewFlowWindow(1024)
	if err != nil {
		t.Fatal(err)
	}

	w.TryAcquire(1024)

	ctx, cancel := context.WithTimeout(
		context.Background(), time.Second,
	)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		result <- w.Acquire(ctx, 1)
	}()

	w.Close()

	if err := <-result; err != ErrWindowClosed {
		t.Fatalf("unexpected error: %v", err)
	}

	if w.TryAcquire(1) {
		t.Fatal("closed window accepted credit")
	}
}

func TestWindowInvalidCredit(t *testing.T) {
	for _, size := range []uint32{
		0, InitialStreamWindow + 1,
	} {
		if _, err := NewFlowWindow(size); err == nil {
			t.Fatal("invalid capacity accepted")
		}
	}

	w, err := NewFlowWindow(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if w.TryAcquire(0) {
		t.Fatal("zero credit accepted")
	}

	if err := w.Release(0); err != ErrInvalidCredit {
		t.Fatal("invalid release accepted")
	}

	if err := w.Acquire(
		context.Background(), 1025,
	); err != ErrInvalidCredit {
		t.Fatal("oversized request accepted")
	}
}
