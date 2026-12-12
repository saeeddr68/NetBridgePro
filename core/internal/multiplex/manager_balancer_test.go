package multiplex

import (
	"errors"
	"testing"
	"time"
)

func setBalancerTestHeartbeat(
	engine *Engine,
	rtt time.Duration,
	misses int,
	failed bool,
) {
	h := engine.router.heartbeat

	h.mu.Lock()
	defer h.mu.Unlock()

	h.rtt = rtt
	h.received = 1
	h.lastPong = time.Now()
	h.misses = misses
	h.failed = failed
}

func newBalancerTestManager(
	t *testing.T,
) (*SessionManager, *Engine, *Engine) {
	t.Helper()

	manager, err := NewSessionManager(2)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(manager.Close)

	a := newLifecycleEngine(t)
	b := newLifecycleEngine(t)

	if _, err := manager.Add(a); err != nil {
		t.Fatal(err)
	}

	if _, err := manager.Add(b); err != nil {
		t.Fatal(err)
	}

	return manager, a, b
}

func assertBalancerSelection(
	t *testing.T,
	manager *SessionManager,
	expected *Engine,
) {
	t.Helper()

	id, engine, err := manager.Best()

	if err != nil || engine != expected {
		t.Fatalf("Best selected wrong engine: %v", err)
	}

	reservation, err := manager.Reserve()

	if err != nil {
		t.Fatal(err)
	}

	defer reservation.Release()

	if reservation.Engine() != expected ||
		reservation.ID() != id {
		t.Fatal("Best and Reserve disagree")
	}
}

func TestManagerBalancerRTTSelection(t *testing.T) {
	manager, a, b := newBalancerTestManager(t)

	setBalancerTestHeartbeat(
		a, 300*time.Millisecond, 0, false,
	)

	setBalancerTestHeartbeat(
		b, 25*time.Millisecond, 0, false,
	)

	assertBalancerSelection(t, manager, b)

	setBalancerTestHeartbeat(
		a, 25*time.Millisecond, 0, false,
	)

	setBalancerTestHeartbeat(
		b, 300*time.Millisecond, 0, false,
	)

	assertBalancerSelection(t, manager, a)

	t.Log("Manager responds to RTT changes")
	t.Log("Best and Reserve select the same engine")
}

func TestManagerBalancerHealthSelection(t *testing.T) {
	manager, a, b := newBalancerTestManager(t)

	setBalancerTestHeartbeat(
		a, 25*time.Millisecond, 1, false,
	)

	setBalancerTestHeartbeat(
		b, 100*time.Millisecond, 0, false,
	)

	assertBalancerSelection(t, manager, b)

	setBalancerTestHeartbeat(
		a, 25*time.Millisecond, 0, false,
	)

	assertBalancerSelection(t, manager, a)

	setBalancerTestHeartbeat(
		a, 25*time.Millisecond, 2, true,
	)

	assertBalancerSelection(t, manager, b)

	setBalancerTestHeartbeat(
		b, 100*time.Millisecond, 2, true,
	)

	if _, _, err := manager.Best(); !errors.Is(
		err, ErrNoAvailableSession,
	) {
		t.Fatalf("unhealthy Best result: %v", err)
	}

	if _, err := manager.Reserve(); !errors.Is(
		err, ErrNoAvailableSession,
	) {
		t.Fatalf("unhealthy Reserve result: %v", err)
	}

	t.Log("Missed heartbeat reduces priority")
	t.Log("Recovered heartbeat restores priority")
	t.Log("Unhealthy sessions excluded")
}

func TestManagerBalancerReservationAwareness(
	t *testing.T,
) {
	manager, a, b := newBalancerTestManager(t)

	setBalancerTestHeartbeat(
		a, 50*time.Millisecond, 0, false,
	)

	setBalancerTestHeartbeat(
		b, 50*time.Millisecond, 0, false,
	)

	first, err := manager.Reserve()

	if err != nil {
		t.Fatal(err)
	}

	defer first.Release()

	if first.Engine() != a {
		t.Fatal("initial deterministic selection failed")
	}

	assertBalancerSelection(t, manager, b)

	first.Release()

	assertBalancerSelection(t, manager, a)

	if manager.Reserved() != 0 {
		t.Fatal("reservation leak")
	}

	if manager.AdmissionAvailable() != 256 {
		t.Fatal("admission capacity mismatch")
	}

	t.Log("Best respects pending reservations")
	t.Log("Released reservation restores priority")
}

func TestManagerBalancerWeightedDistribution(
	t *testing.T,
) {
	manager, a, b := newBalancerTestManager(t)

	setBalancerTestHeartbeat(
		a, 25*time.Millisecond, 0, false,
	)

	setBalancerTestHeartbeat(
		b, 400*time.Millisecond, 0, false,
	)

	reservations := make([]*Reservation, 0, 256)
	counts := make(map[*Engine]int)

	defer func() {
		for _, reservation := range reservations {
			reservation.Release()
		}
	}()

	for i := 0; i < 128; i++ {
		reservation, err := manager.Reserve()

		if err != nil {
			t.Fatal(err)
		}

		reservations = append(
			reservations, reservation,
		)

		counts[reservation.Engine()]++
	}

	if counts[a] <= counts[b] ||
		counts[b] == 0 {
		t.Fatalf(
			"incorrect weighted distribution: %d/%d",
			counts[a], counts[b],
		)
	}

	t.Logf(
		"First 128 reservations: fast=%d slow=%d",
		counts[a], counts[b],
	)

	for i := 128; i < 256; i++ {
		reservation, err := manager.Reserve()

		if err != nil {
			t.Fatal(err)
		}

		reservations = append(
			reservations, reservation,
		)

		counts[reservation.Engine()]++
	}

	if counts[a] != 128 || counts[b] != 128 {
		t.Fatal("full capacity not distributed correctly")
	}

	if _, err := manager.Reserve(); !errors.Is(
		err, ErrNoAvailableSession,
	) {
		t.Fatalf("unexpected capacity result: %v", err)
	}

	if _, _, err := manager.Best(); !errors.Is(
		err, ErrNoAvailableSession,
	) {
		t.Fatalf("Best ignored full capacity: %v", err)
	}

	for _, reservation := range reservations {
		reservation.Release()
	}

	if manager.Reserved() != 0 ||
		manager.AdmissionAvailable() != 256 {
		t.Fatal("capacity not fully restored")
	}

	t.Log("Faster session receives higher priority")
	t.Log("Slower session remains usable")
	t.Log("Both sessions reach full capacity safely")
	t.Log("All 256 admission slots restored")
}
