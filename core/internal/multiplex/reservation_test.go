package multiplex

import (
	"errors"
	"sync"
	"testing"
)

func TestReservationConcurrentCapacity(t *testing.T) {
	manager := newTestSessionManager(t)

	for i := 0; i < 4; i++ {
		_, engine, _, _ := enginePair(t)

		if _, err := manager.Add(engine); err != nil {
			t.Fatal(err)
		}
	}

	const requests = 1024

	type result struct {
		reservation *Reservation
		err         error
	}

	results := make(chan result, requests)
	start := make(chan struct{})

	var wg sync.WaitGroup

	for i := 0; i < requests; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			<-start

			reservation, err := manager.Reserve()

			results <- result{
				reservation: reservation,
				err:         err,
			}
		}()
	}

	close(start)
	wg.Wait()
	close(results)

	accepted := make([]*Reservation, 0, 512)
	distribution := make(map[uint64]int)
	rejected := 0

	for item := range results {
		if item.err != nil {
			if !errors.Is(
				item.err,
				ErrNoAvailableSession,
			) {
				t.Fatal(item.err)
			}

			rejected++
			continue
		}

		accepted = append(
			accepted,
			item.reservation,
		)

		distribution[item.reservation.ID()]++
	}

	if len(accepted) != 512 || rejected != 512 {
		t.Fatalf(
			"accepted=%d rejected=%d",
			len(accepted),
			rejected,
		)
	}

	for id := uint64(1); id <= 4; id++ {
		if distribution[id] != 128 {
			t.Fatalf(
				"session %d reserved %d slots",
				id,
				distribution[id],
			)
		}

		t.Logf(
			"Session %d: %d/128 reserved",
			id,
			distribution[id],
		)
	}

	if manager.Reserved() != 512 ||
		manager.AdmissionAvailable() != 0 {
		t.Fatal("incorrect reservation accounting")
	}

	if _, err := manager.Reserve(); !errors.Is(err, ErrNoAvailableSession) {
		t.Fatalf("overbooking accepted: %v", err)
	}

	t.Logf("Concurrent requests: %d", requests)
	t.Logf("Accepted reservations: %d", len(accepted))
	t.Logf("Rejected excess requests: %d", rejected)

	// Concurrent duplicate releases must be safe.
	for _, reservation := range accepted {
		for i := 0; i < 2; i++ {
			wg.Add(1)

			go func(r *Reservation) {
				defer wg.Done()
				r.Release()
			}(reservation)
		}
	}

	wg.Wait()

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 512 {
		t.Fatal("reservation capacity was not restored")
	}

	t.Log("No overbooking detected")
	t.Log("Concurrent duplicate release verified")
	t.Log("All 512 slots restored")
}

func TestReservationExistingStreams(t *testing.T) {
	manager := newTestSessionManager(t)

	_, engine, _, _ := enginePair(t)

	if _, err := manager.Add(engine); err != nil {
		t.Fatal(err)
	}

	streams := make([]*Stream, 0, 32)

	for i := 0; i < 32; i++ {
		stream, err := engine.session.Allocate()

		if err != nil {
			t.Fatal(err)
		}

		streams = append(streams, stream)
	}

	reservations := make([]*Reservation, 0, 96)

	for i := 0; i < 96; i++ {
		reservation, err := manager.Reserve()

		if err != nil {
			t.Fatal(err)
		}

		reservations = append(
			reservations,
			reservation,
		)
	}

	if manager.AdmissionAvailable() != 0 ||
		manager.Reserved() != 96 ||
		engine.Count() != 32 {
		t.Fatal("incorrect mixed capacity accounting")
	}

	if _, err := manager.Reserve(); !errors.Is(err, ErrNoAvailableSession) {
		t.Fatalf("capacity exceeded: %v", err)
	}

	for _, reservation := range reservations {
		reservation.Release()
	}

	if manager.AdmissionAvailable() != 96 {
		t.Fatal("reservation release affected active streams")
	}

	for _, stream := range streams {
		engine.session.Remove(stream.ID())
	}

	if manager.AdmissionAvailable() != 128 {
		t.Fatal("full capacity not restored")
	}

	t.Log("32 allocated streams + 96 reservations")
	t.Log("Combined capacity limit enforced")
	t.Log("All 128 slots restored")
}

func TestReservationSessionRemoval(t *testing.T) {
	manager := newTestSessionManager(t)

	_, a, _, _ := enginePair(t)
	_, b, _, _ := enginePair(t)

	idA, err := manager.Add(a)
	if err != nil {
		t.Fatal(err)
	}

	idB, err := manager.Add(b)
	if err != nil {
		t.Fatal(err)
	}

	first, err := manager.Reserve()

	if err != nil || first.ID() != idA {
		t.Fatalf("unexpected first reservation: %v", err)
	}

	second, err := manager.Reserve()

	if err != nil || second.ID() != idB {
		t.Fatalf("unexpected second reservation: %v", err)
	}

	if !manager.Remove(idA) {
		t.Fatal("session removal failed")
	}

	if manager.Reserved() != 1 ||
		manager.AdmissionAvailable() != 127 {
		t.Fatal("removed session affected healthy capacity")
	}

	_, replacement, _, _ := enginePair(t)

	idC, err := manager.Add(replacement)

	if err != nil || idC == idA {
		t.Fatalf("replacement registration failed: %v", err)
	}

	third, err := manager.Reserve()

	if err != nil || third.ID() != idC {
		t.Fatalf("replacement selection failed: %v", err)
	}

	first.Release()

	if manager.Reserved() != 2 ||
		manager.AdmissionAvailable() != 254 {
		t.Fatal("stale release affected replacement")
	}

	second.Release()
	third.Release()

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 256 {
		t.Fatal("capacity not restored")
	}

	t.Log("Removed session excluded from admission")
	t.Log("Replacement session selected")
	t.Log("Stale reservation release isolated")
}

func TestReservationManagerClosed(t *testing.T) {
	manager := newTestSessionManager(t)

	_, engine, _, _ := enginePair(t)

	if _, err := manager.Add(engine); err != nil {
		t.Fatal(err)
	}

	reservation, err := manager.Reserve()

	if err != nil {
		t.Fatal(err)
	}

	manager.Close()

	if _, err := manager.Reserve(); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("closed manager accepted reservation: %v", err)
	}

	reservation.Release()
	reservation.Release()

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 0 {
		t.Fatal("closed manager exposes capacity")
	}

	t.Log("Closed manager rejects reservations")
	t.Log("Outstanding reservation safely released")
}
