package multiplex

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestManagerConcurrentShutdown(t *testing.T) {
	manager := newTestSessionManager(t)

	engines := make([]*Engine, 4)
	ids := make([]uint64, 4)

	for i := range engines {
		_, engine, _, _ := enginePair(t)

		id, err := manager.Add(engine)
		if err != nil {
			t.Fatal(err)
		}

		engines[i] = engine
		ids[i] = id
	}

	reservations := make([]*Reservation, 128)

	for i := range reservations {
		reservation, err := manager.Reserve()
		if err != nil {
			t.Fatal(err)
		}

		reservations[i] = reservation
	}

	start := make(chan struct{})
	finished := make(chan struct{})
	failures := make(chan string, 64)

	var wg sync.WaitGroup

	for i := 0; i < 64; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			<-start

			manager.Close()

			select {
			case <-manager.Done():
			default:
				failures <- "Close returned before Done"
			}

			for _, engine := range engines {
				select {
				case <-engine.Done():
				default:
					failures <- "Engine still running"
					return
				}
			}
		}()
	}

	for _, id := range ids {
		wg.Add(1)

		go func(id uint64) {
			defer wg.Done()
			<-start
			manager.Remove(id)
		}(id)
	}

	for _, reservation := range reservations {
		wg.Add(1)

		go func(r *Reservation) {
			defer wg.Done()
			<-start
			r.Release()
		}(reservation)
	}

	close(start)

	go func() {
		wg.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("Concurrent shutdown did not finish")
	}

	close(failures)

	for failure := range failures {
		t.Error(failure)
	}

	status := manager.Status()

	if !status.Closed ||
		status.Sessions != 0 ||
		status.Active != 0 ||
		status.Available != 0 ||
		manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 0 {
		t.Fatalf("Invalid final state: %+v", status)
	}

	t.Log("64 concurrent Close calls completed")
	t.Log("4 concurrent Remove calls completed")
	t.Log("128 reservations safely released")
	t.Log("All four engines terminated")
	t.Log("Manager shutdown completed")
}

func TestManagerShutdownDuringOpen(t *testing.T) {
	manager := newTestSessionManager(t)

	_, engine, _, _ := enginePair(t)

	if _, err := manager.Add(engine); err != nil {
		t.Fatal(err)
	}

	// Hold the Open ordering lock to ensure an
	// admission request remains in progress.
	engine.opener.orderMu.Lock()

	locked := true
	defer func() {
		if locked {
			engine.opener.orderMu.Unlock()
		}
	}()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		stream, err := manager.Open(ctx, "tcp-main")

		if stream != nil {
			stream.Close()
		}

		result <- err
	}()

	deadline := time.Now().Add(2 * time.Second)

	for manager.Reserved() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("Open did not reserve capacity")
		}

		time.Sleep(time.Millisecond)
	}

	manager.Close()

	engine.opener.orderMu.Unlock()
	locked = false

	select {
	case err := <-result:
		if !errors.Is(err, ErrSessionClosed) &&
			!errors.Is(err, ErrManagerClosed) {
			t.Fatalf("Unexpected Open result: %v", err)
		}

	case <-time.After(3 * time.Second):
		t.Fatal("Pending Open did not terminate")
	}

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 0 ||
		engine.Count() != 0 {
		t.Fatal("Shutdown retained stream capacity")
	}

	t.Log("Shutdown during pending Open verified")
	t.Log("Pending Open rejected after shutdown")
	t.Log("No remaining stream capacity")
}
