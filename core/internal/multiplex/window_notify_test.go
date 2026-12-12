package multiplex

import (
	"context"
	"errors"

	"testing"
	"time"
)

func TestWindowNotificationGenerations(t *testing.T) {
	w, err := NewFlowWindow(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.changed != nil {
		t.Fatal("premature notification allocation")
	}

	w.notify()

	if w.changed != nil {
		t.Fatal("notification allocated without waiters")
	}

	first := w.waitLocked()
	second := w.waitLocked()

	if first != second {
		t.Fatal("waiters did not share generation")
	}

	w.notify()

	select {
	case <-first:
	default:
		t.Fatal("old generation not closed")
	}

	if w.changed != nil {
		t.Fatal("unused generation retained")
	}

	next := w.waitLocked()

	if next == first {
		t.Fatal("old generation reused")
	}

	select {
	case <-next:
		t.Fatal("new generation already closed")
	default:
	}

	w.notify()

	select {
	case <-next:
	default:
		t.Fatal("new generation not notified")
	}
}

func TestWindowNotificationWakeup(t *testing.T) {
	for _, action := range []string{
		"release", "close", "cancel",
	} {
		t.Run(action, func(t *testing.T) {
			w, err := NewFlowWindow(1024)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()

			ctx, cancel := context.WithTimeout(
				context.Background(), 3*time.Second,
			)
			defer cancel()

			if err := w.Acquire(ctx, 1024); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)

			go func() {
				done <- w.Acquire(ctx, 512)
			}()

			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()

			for {
				w.mu.Lock()
				waiting := w.changed != nil
				w.mu.Unlock()

				if waiting {
					break
				}

				select {
				case <-ctx.Done():
					t.Fatal("waiter did not register")
				case <-ticker.C:
				}
			}

			switch action {
			case "release":
				if err := w.Release(512); err != nil {
					t.Fatal(err)
				}
			case "close":
				w.Close()
			case "cancel":
				cancel()
			}

			select {
			case err := <-done:
				switch action {
				case "release":
					if err != nil || w.Available() != 0 {
						t.Fatalf("credit failure: %v", err)
					}
				case "close":
					if !errors.Is(err, ErrWindowClosed) {
						t.Fatalf("expected close: %v", err)
					}
				case "cancel":
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("expected cancel: %v", err)
					}
				}
			case <-time.After(3 * time.Second):
				t.Fatal("waiter timeout")
			}
		})
	}
}

func TestWindowNotificationMultipleWaiters(t *testing.T) {
	const workers = 32
	const credit = 1024

	w, err := NewFlowWindow(workers * credit)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	if err := w.Acquire(ctx, workers*credit); err != nil {
		t.Fatal(err)
	}

	ready := make(chan struct{}, workers)
	done := make(chan error, workers)

	for i := 0; i < workers; i++ {
		go func() {
			ready <- struct{}{}
			done <- w.Acquire(ctx, credit)
		}()
	}

	for i := 0; i < workers; i++ {
		<-ready
	}

	for i := 0; i < workers; i++ {
		if err := w.Release(credit); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < workers; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("multiple waiter timeout")
		}
	}

	if w.Available() != 0 {
		t.Fatal("credit accounting mismatch")
	}
}
