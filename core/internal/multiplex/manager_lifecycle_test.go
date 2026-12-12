package multiplex

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func newLifecycleEngine(t *testing.T) *Engine {
	t.Helper()

	left, right := net.Pipe()

	engine, err := NewEngine(
		context.Background(),
		left,
		MaxStreamsPerSession,
		true,
		nil,
	)

	if err != nil {
		left.Close()
		right.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		right.Close()
		engine.Close()
		<-engine.Done()
	})

	return engine
}

func TestManagerRetiringDuplicate(t *testing.T) {
	manager, err := NewSessionManager(4)

	if err != nil {
		t.Fatal(err)
	}

	defer manager.Close()

	engine := newLifecycleEngine(t)

	// Simulate the protected retirement interval.
	manager.mu.Lock()
	manager.retiring[engine] = struct{}{}
	manager.mu.Unlock()

	defer func() {
		manager.mu.Lock()
		delete(manager.retiring, engine)
		manager.mu.Unlock()
	}()

	_, err = manager.Add(engine)

	if !errors.Is(err, ErrSessionExists) {
		t.Fatalf("unexpected error: %v", err)
	}

	if manager.Status().Sessions != 0 {
		t.Fatal("retiring engine registered again")
	}

	t.Log("Retiring engine registration rejected")
}

func TestManagerRetiringCapacity(t *testing.T) {
	manager, err := NewSessionManager(1)

	if err != nil {
		t.Fatal(err)
	}

	defer manager.Close()

	old := newLifecycleEngine(t)
	replacement := newLifecycleEngine(t)

	manager.mu.Lock()
	manager.retiring[old] = struct{}{}
	manager.mu.Unlock()

	defer func() {
		manager.mu.Lock()
		delete(manager.retiring, old)
		manager.mu.Unlock()
	}()

	_, err = manager.Add(replacement)

	if !errors.Is(err, ErrManagerFull) {
		t.Fatalf("unexpected error: %v", err)
	}

	old.Close()
	<-old.Done()

	manager.mu.Lock()
	delete(manager.retiring, old)
	manager.mu.Unlock()

	id, err := manager.Add(replacement)

	if err != nil || id == 0 {
		t.Fatalf("replacement rejected: %v", err)
	}

	if manager.AdmissionAvailable() != 128 {
		t.Fatal("replacement capacity not restored")
	}

	t.Log("Retiring engine retains capacity")
	t.Log("Replacement accepted after retirement")
}

func TestManagerAutomaticReservationCleanup(t *testing.T) {
	manager, err := NewSessionManager(1)

	if err != nil {
		t.Fatal(err)
	}

	defer manager.Close()

	engine := newLifecycleEngine(t)

	id, err := manager.Add(engine)

	if err != nil {
		t.Fatal(err)
	}

	reservations := make([]*Reservation, 128)

	for i := range reservations {
		reservation, err := manager.Reserve()

		if err != nil {
			t.Fatal(err)
		}

		reservations[i] = reservation
	}

	if manager.Reserved() != 128 {
		t.Fatal("reservation count mismatch")
	}

	engine.Close()
	<-engine.Done()

	deadline := time.Now().Add(3 * time.Second)

	for {
		manager.mu.Lock()

		_, registered := manager.sessions[id]
		_, reserved := manager.reserved[id]

		manager.mu.Unlock()

		if !registered {
			if reserved {
				t.Fatal("stale reservation counter retained")
			}

			break
		}

		if time.Now().After(deadline) {
			t.Fatal("automatic removal timed out")
		}

		time.Sleep(time.Millisecond)
	}

	replacement := newLifecycleEngine(t)

	newID, err := manager.Add(replacement)

	if err != nil {
		t.Fatal(err)
	}

	if newID == id {
		t.Fatal("session ID reused")
	}

	fresh, err := manager.Reserve()

	if err != nil {
		t.Fatal(err)
	}

	defer fresh.Release()

	for _, reservation := range reservations {
		reservation.Release()
		reservation.Release()
	}

	if manager.Reserved() != 1 {
		t.Fatal("stale release affected replacement")
	}

	if manager.AdmissionAvailable() != 127 {
		t.Fatal("replacement admission count incorrect")
	}

	t.Log("128 stale reservations removed automatically")
	t.Log("Replacement session remains isolated")
	t.Log("Repeated stale release safely handled")
}
