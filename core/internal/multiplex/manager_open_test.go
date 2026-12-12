package multiplex

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestManagedOpenConcurrent(t *testing.T) {
	manager := newTestSessionManager(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		8*time.Second,
	)
	defer cancel()

	var acceptWG sync.WaitGroup

	for i := 0; i < 4; i++ {
		_, initiator, responder, listener := enginePair(t)

		if _, err := manager.Add(initiator); err != nil {
			t.Fatal(err)
		}

		acceptWG.Add(2)

		go func(e *Engine) {
			defer acceptWG.Done()

			for {
				accepted, err := e.Accept(ctx)
				if err != nil {
					return
				}

				t.Cleanup(func() {
					accepted.Conn.Close()
				})
			}
		}(responder)

		go func() {
			defer acceptWG.Done()

			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}

				t.Cleanup(func() {
					conn.Close()
				})
			}
		}()

		t.Cleanup(func() {
			listener.Close()
		})
	}

	t.Cleanup(func() {
		cancel()
		manager.Close()
	})

	const requests = 128

	type result struct {
		stream *ManagedStream
		err    error
	}

	results := make(chan result, requests)
	start := make(chan struct{})

	var wg sync.WaitGroup

	for i := 0; i < requests; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			<-start

			stream, err := manager.Open(
				ctx,
				"tcp-main",
			)

			results <- result{
				stream: stream,
				err:    err,
			}
		}()
	}

	close(start)
	wg.Wait()
	close(results)

	streams := make([]*ManagedStream, 0, requests)
	distribution := make(map[uint64]int)

	for item := range results {
		if item.err != nil {
			t.Errorf("managed open failed: %v", item.err)
			continue
		}

		streams = append(streams, item.stream)
		distribution[item.stream.SessionID()]++
	}

	defer func() {
		for _, stream := range streams {
			stream.Close()
		}
	}()

	if len(streams) != requests {
		t.Fatalf(
			"opened %d/%d streams",
			len(streams),
			requests,
		)
	}

	status := manager.Status()

	if status.Active != requests ||
		status.Available != 512-requests ||
		manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 512-requests {
		t.Fatalf(
			"incorrect capacity accounting: %+v",
			status,
		)
	}

	if len(distribution) != 4 {
		t.Fatalf(
			"not all sessions used: %v",
			distribution,
		)
	}

	for id := uint64(1); id <= 4; id++ {
		t.Logf(
			"Session %d: %d active streams",
			id,
			distribution[id],
		)
	}

	for _, stream := range streams {
		stream.Close()
	}

	if manager.Status().Active != 0 ||
		manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 512 {
		t.Fatal("capacity not fully restored")
	}

	t.Logf("Successfully opened streams: %d", requests)
	t.Log("All four sessions used")
	t.Log("No outstanding reservations")
	t.Log("All 512 admission slots restored")
}

func TestManagedOpenRejected(t *testing.T) {
	manager := newTestSessionManager(t)

	ctx, engine, _, _ := enginePair(t)

	if _, err := manager.Add(engine); err != nil {
		t.Fatal(err)
	}

	stream, err := manager.Open(
		ctx,
		"unknown-mapping",
	)

	if stream != nil ||
		!errors.Is(err, ErrOpenRejected) {
		t.Fatalf("unexpected result: %v", err)
	}

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 128 ||
		engine.Count() != 0 {
		t.Fatal("rejected open retained capacity")
	}

	if !engineHealthy(engine) {
		t.Fatal("rejected mapping damaged session")
	}

	t.Log("Unknown mapping rejected")
	t.Log("Reservation automatically released")
	t.Log("Session remains healthy")
}

func TestManagedOpenCancelled(t *testing.T) {
	manager := newTestSessionManager(t)

	_, engine, _, _ := enginePair(t)

	if _, err := manager.Add(engine); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	stream, err := manager.Open(ctx, "tcp-main")

	if stream != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation result: %v", err)
	}

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 128 {
		t.Fatal("cancelled request retained capacity")
	}

	t.Log("Cancelled request rejected")
	t.Log("No capacity leaked")
}

func TestManagedOpenUnavailable(t *testing.T) {
	manager := newTestSessionManager(t)

	ctx := context.Background()

	_, err := manager.Open(ctx, "tcp-main")

	if !errors.Is(err, ErrNoAvailableSession) {
		t.Fatalf("unexpected empty manager error: %v", err)
	}

	manager.Close()

	_, err = manager.Open(ctx, "tcp-main")

	if !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("unexpected closed manager error: %v", err)
	}

	t.Log("Empty manager handled correctly")
	t.Log("Closed manager rejects Open")
}
