package multiplex

import (
	"context"
	"net"
	"testing"
)

func TestAdmissionReservationDoubleAccounting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	left, right := net.Pipe()
	defer right.Close()
	defer left.Close()

	engine, err := NewEngine(ctx, left, 2, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	manager, err := NewSessionManager(1)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	if _, err := manager.Add(engine); err != nil {
		t.Fatal(err)
	}

	reservation, err := manager.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Release()

	if got := manager.AdmissionAvailable(); got != 1 {
		t.Fatalf("initial reservation: available=%d want=1", got)
	}

	// Model the interval after allocation and before
	// acknowledgement, after atomic reservation transfer.
	stream, err := reservation.allocate()
	if err != nil {
		t.Fatal(err)
	}
	defer engine.session.Remove(stream.ID())

	t.Logf(
		"Allocated=%d EngineAvailable=%d Reserved=%d AdmissionAvailable=%d",
		engine.Count(),
		engine.Available(),
		manager.Reserved(),
		manager.AdmissionAvailable(),
	)

	if manager.Reserved() != 0 || engine.Count() != 1 {
		t.Fatal("reservation was not atomically consumed")
	}

	if got := manager.AdmissionAvailable(); got != 1 {
		t.Fatalf("ADMISSION_DOUBLE_ACCOUNTING: available=%d want=1", got)
	}

	reservation.Release()
	reservation.Release()

	if _, err := reservation.allocate(); err == nil {
		t.Fatal("consumed reservation reused")
	}

	if got := manager.AdmissionAvailable(); got != 1 {
		t.Fatalf("duplicate release changed capacity: %d", got)
	}

	second, err := manager.Reserve()
	if err != nil {
		t.Fatalf("remaining slot rejected: %v", err)
	}
	defer second.Release()

	if got := manager.AdmissionAvailable(); got != 0 {
		t.Fatalf("capacity exhausted: available=%d want=0", got)
	}
}
