package multiplex

import (
	"context"
	"testing"
	"time"
)

func newStabilitySupervisor(
	t *testing.T,
	stable time.Duration,
) (*ReconnectSupervisor, *supervisorTestFactory) {
	t.Helper()

	config := failureTestConfig()
	config.StableDuration = stable

	factory := &supervisorTestFactory{
		engines: make(map[int]*Engine),
	}

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		factory.create,
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		supervisor.Close()

		factory.mu.Lock()
		defer factory.mu.Unlock()

		for _, peer := range factory.peers {
			peer.Close()
		}
	})

	return supervisor, factory
}

func waitStableConnection(
	t *testing.T,
	supervisor *ReconnectSupervisor,
	generation uint64,
) SupervisorSlotStatus {
	t.Helper()

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 1 &&
				st.Slots[0].Connections == generation
		},
	)

	return status.Slots[0]
}

func TestSupervisorUnstableConnectionBackoff(
	t *testing.T,
) {
	supervisor, factory := newStabilitySupervisor(
		t, 30*time.Second,
	)

	waitStableConnection(t, supervisor, 1)

	expected := []time.Duration{
		20 * time.Millisecond,
		40 * time.Millisecond,
		80 * time.Millisecond,
		80 * time.Millisecond,
	}

	for i, minimum := range expected {
		engines, _ := factory.snapshot()

		disconnectedAt := time.Now()

		if err := engines[1].conn.Close(); err != nil {
			t.Fatal(err)
		}

		slot := waitStableConnection(
			t,
			supervisor,
			uint64(i+2),
		)

		elapsed := slot.ConnectedAt.Sub(disconnectedAt)

		if elapsed < minimum {
			t.Fatalf(
				"retry %d: got %v want at least %v",
				i+1, elapsed, minimum,
			)
		}

		t.Logf(
			"Unstable recovery %d: %v",
			i+1, elapsed,
		)
	}

	slot := supervisor.Status().Slots[0]

	if slot.Connections != 5 ||
		slot.Disconnects != 4 ||
		slot.Attempts != 5 {
		t.Fatalf("unexpected state: %+v", slot)
	}

	t.Log("Unstable connections preserve backoff")
}

func TestSupervisorStableConnectionReset(
	t *testing.T,
) {
	stable := 500 * time.Millisecond

	supervisor, factory := newStabilitySupervisor(
		t, stable,
	)

	waitStableConnection(t, supervisor, 1)

	for generation := uint64(2); generation <= 4; generation++ {
		engines, _ := factory.snapshot()

		if err := engines[1].conn.Close(); err != nil {
			t.Fatal(err)
		}

		waitStableConnection(
			t, supervisor, generation,
		)
	}

	time.Sleep(stable + 50*time.Millisecond)

	engines, _ := factory.snapshot()

	if err := engines[1].conn.Close(); err != nil {
		t.Fatal(err)
	}

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return !st.Slots[0].NextRetry.IsZero() ||
				st.Slots[0].Connections >= 5
		},
	)

	slot := status.Slots[0]

	if slot.NextRetry.IsZero() {
		t.Fatal("retry observation window missed")
	}

	remaining := time.Until(slot.NextRetry)

	if remaining > 20*time.Millisecond {
		t.Fatalf(
			"backoff did not reset: %v",
			remaining,
		)
	}

	waitStableConnection(t, supervisor, 5)

	t.Log("Stable connection resets retry backoff")
}
