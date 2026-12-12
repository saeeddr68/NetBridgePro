package multiplex

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestSupervisorFullDataRecovery(t *testing.T) {
	supervisor, f := newDataIntegration(t)

	before, created := f.snapshot()

	if len(before) != 4 || created != 4 {
		t.Fatal("incorrect initial session count")
	}

	for slot := 1; slot <= 4; slot++ {
		_, conn, done := openDataIntegrationStream(
			t, before[slot].iran,
		)

		verifyIntegrationEcho(
			t, conn, byte(slot),
		)

		finishIntegrationStream(t, conn, done)
	}

	waitIntegrationCondition(t, func() bool {
		return f.manager.AdmissionAvailable() == 512
	})

	t.Log("All four initial sessions transferred exact payloads")

	var wg sync.WaitGroup

	for _, pair := range before {
		wg.Add(1)

		go func(p integrationEnginePair) {
			defer wg.Done()
			p.foreign.conn.Close()
		}(pair)
	}

	wg.Wait()

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 0 &&
			f.manager.Status().Sessions == 0 &&
			f.manager.AdmissionAvailable() == 0
	})

	t.Log("All four transports interrupted")
	t.Log("Manager capacity correctly reduced to zero")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)

	stream, err := f.manager.Open(ctx, "tcp-main")
	cancel()

	if stream != nil {
		stream.Close()
		t.Fatal("stream opened during complete outage")
	}

	if !errors.Is(err, ErrNoAvailableSession) {
		t.Fatalf("unexpected outage error: %v", err)
	}

	if f.manager.Reserved() != 0 {
		t.Fatal("reservation retained during outage")
	}

	t.Log("New stream safely rejected during complete outage")

	for _, pair := range before {
		for _, engine := range []*Engine{
			pair.iran, pair.foreign,
		} {
			select {
			case <-engine.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("old engine did not terminate")
			}
		}
	}

	t.Log("All eight original engines terminated")

	f.allowRecovery()

	waitIntegrationCondition(t, func() bool {
		status := supervisor.Status()

		if status.Online != 4 ||
			f.manager.Status().Sessions != 4 ||
			f.manager.AdmissionAvailable() != 512 {
			return false
		}

		for _, slot := range status.Slots {
			if slot.Connections != 2 {
				return false
			}
		}

		return true
	})

	after, created := f.snapshot()

	if len(after) != 4 || created != 8 {
		t.Fatalf(
			"unexpected replacement count: %d",
			created,
		)
	}

	oldIDs := make(map[uint64]bool)
	newIDs := make(map[uint64]bool)

	for _, pair := range before {
		oldIDs[pair.id] = true
	}

	for slot := 1; slot <= 4; slot++ {
		old := before[slot]
		replacement := after[slot]

		if oldIDs[replacement.id] ||
			newIDs[replacement.id] {
			t.Fatal("duplicate or reused session ID")
		}

		newIDs[replacement.id] = true

		if old.iran == replacement.iran ||
			old.foreign == replacement.foreign {
			t.Fatal("old engine reused")
		}

		if !engineHealthy(replacement.iran) ||
			!engineHealthy(replacement.foreign) {
			t.Fatal("replacement engine unhealthy")
		}

		_, conn, done := openDataIntegrationStream(
			t, replacement.iran,
		)

		verifyIntegrationEcho(
			t, conn, byte(slot+100),
		)

		finishIntegrationStream(t, conn, done)

		t.Logf(
			"Replacement slot %d: payload verified",
			slot,
		)
	}

	status := supervisor.Status()

	for _, slot := range status.Slots {
		if slot.Connections != 2 ||
			slot.Disconnects != 1 {
			t.Fatalf(
				"unexpected recovery counters: %+v",
				slot,
			)
		}
	}

	waitIntegrationCondition(t, func() bool {
		return f.manager.Status().Active == 0 &&
			f.manager.Reserved() == 0 &&
			f.manager.AdmissionAvailable() == 512
	})

	t.Log("Exactly four replacement pairs created")
	t.Log("Eight exact 1 MiB echo transfers verified")
	t.Log("Total application payload: 16 MiB bidirectional")
	t.Log("All 512 admission slots restored")

	supervisor.Close()
	f.manager.Close()

	for _, pair := range after {
		for _, engine := range []*Engine{
			pair.iran, pair.foreign,
		} {
			select {
			case <-engine.Done():
			default:
				t.Fatal("replacement engine still running")
			}
		}
	}

	if !supervisor.Status().Closed ||
		!f.manager.Status().Closed ||
		f.manager.AdmissionAvailable() != 0 {
		t.Fatal("incomplete shutdown")
	}

	t.Log("All replacement engines terminated")
	t.Log("Manager and supervisor shutdown verified")
}
