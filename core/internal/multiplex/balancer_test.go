package multiplex

import (
	"testing"
	"time"
)

func testBalanceCandidate(
	id uint64,
	available int,
	reserved int,
	rtt time.Duration,
) balanceCandidate {
	return balanceCandidate{
		ID:        id,
		Available: available,
		Reserved:  reserved,
		Heartbeat: HeartbeatStatus{
			Healthy:  true,
			Received: 1,
			RTT:      rtt,
		},
	}
}

func TestBalancerCapacity(t *testing.T) {
	a := testBalanceCandidate(
		1, 100, 0, 50*time.Millisecond,
	)

	b := testBalanceCandidate(
		2, 128, 0, 50*time.Millisecond,
	)

	selected, ok := chooseBalanceCandidate(
		[]balanceCandidate{a, b},
	)

	if !ok || selected.ID != 2 {
		t.Fatal("higher capacity not selected")
	}
}

func TestBalancerRTT(t *testing.T) {
	a := testBalanceCandidate(
		1, 128, 0, 300*time.Millisecond,
	)

	b := testBalanceCandidate(
		2, 128, 0, 25*time.Millisecond,
	)

	selected, ok := chooseBalanceCandidate(
		[]balanceCandidate{a, b},
	)

	if !ok || selected.ID != 2 {
		t.Fatal("lower RTT not preferred")
	}
}

func TestBalancerReservations(t *testing.T) {
	a := testBalanceCandidate(
		1, 128, 40, 50*time.Millisecond,
	)

	b := testBalanceCandidate(
		2, 100, 0, 50*time.Millisecond,
	)

	selected, ok := chooseBalanceCandidate(
		[]balanceCandidate{a, b},
	)

	if !ok || selected.ID != 2 {
		t.Fatal("reservations not respected")
	}
}

func TestBalancerHeartbeatMiss(t *testing.T) {
	a := testBalanceCandidate(
		1, 128, 0, 50*time.Millisecond,
	)

	a.Heartbeat.Misses = 1

	b := testBalanceCandidate(
		2, 110, 0, 50*time.Millisecond,
	)

	selected, ok := chooseBalanceCandidate(
		[]balanceCandidate{a, b},
	)

	if !ok || selected.ID != 2 {
		t.Fatal("unstable session not deprioritized")
	}
}

func TestBalancerRejectUnavailable(t *testing.T) {
	a := testBalanceCandidate(1, 128, 0, 0)
	a.Heartbeat.Healthy = false

	b := testBalanceCandidate(2, 128, 128, 0)

	c := testBalanceCandidate(3, 0, 0, 0)

	d := testBalanceCandidate(4, 128, 0, 0)
	d.Heartbeat.Misses = HeartbeatMaxMisses

	e := testBalanceCandidate(5, 128, -1, 0)

	f := testBalanceCandidate(0, 128, 0, 0)

	_, ok := chooseBalanceCandidate(
		[]balanceCandidate{a, b, c, d, e, f},
	)

	if ok {
		t.Fatal("invalid session selected")
	}
}

func TestBalancerUnknownRTT(t *testing.T) {
	a := testBalanceCandidate(1, 128, 0, 0)
	a.Heartbeat.Received = 0

	score, ok := a.score()

	if !ok ||
		score != 128-BalancerUnknownRTTPenalty {
		t.Fatal("unknown RTT incorrectly scored")
	}
}

func TestBalancerBoundedRTTPenalty(t *testing.T) {
	a := testBalanceCandidate(
		1, 128, 0, 24*time.Hour,
	)

	score, ok := a.score()

	if !ok ||
		score != 128-BalancerMaxRTTPenalty {
		t.Fatal("RTT penalty not bounded")
	}
}

func TestBalancerDeterministicTie(t *testing.T) {
	a := testBalanceCandidate(4, 128, 0, 0)
	b := testBalanceCandidate(2, 128, 0, 0)

	for i := 0; i < 1000; i++ {
		selected, ok := chooseBalanceCandidate(
			[]balanceCandidate{a, b},
		)

		if !ok || selected.ID != 2 {
			t.Fatal("non-deterministic selection")
		}

		a, b = b, a
	}
}

func TestBalancerNegativeScoreStillEligible(t *testing.T) {
	a := testBalanceCandidate(
		1, 1, 0, time.Second,
	)

	a.Heartbeat.Misses = 1

	selected, ok := chooseBalanceCandidate(
		[]balanceCandidate{a},
	)

	if !ok || selected.ID != 1 {
		t.Fatal("remaining healthy capacity discarded")
	}
}

func TestBalancerFullCapacityDistribution(t *testing.T) {
	candidates := make([]balanceCandidate, 4)

	for i := range candidates {
		candidates[i] = testBalanceCandidate(
			uint64(i+1),
			128,
			0,
			time.Duration(i+1)*25*time.Millisecond,
		)
	}

	for i := 0; i < 512; i++ {
		selected, ok := chooseBalanceCandidate(
			candidates,
		)

		if !ok {
			t.Fatalf("capacity exhausted at %d", i)
		}

		candidates[selected.ID-1].Reserved++
	}

	for _, candidate := range candidates {
		if candidate.Reserved != 128 {
			t.Fatal("incorrect reservation distribution")
		}
	}

	if _, ok := chooseBalanceCandidate(candidates); ok {
		t.Fatal("capacity exceeded")
	}

	t.Log("All 512 admission slots distributed")
	t.Log("No candidate exceeded 128 reservations")
}
