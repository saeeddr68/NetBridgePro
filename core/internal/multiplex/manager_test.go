package multiplex

import (
	"errors"
	"testing"
	"time"
)

func newTestSessionManager(
	t *testing.T,
) *SessionManager {
	t.Helper()

	manager, err := NewSessionManager(
		MaxManagedSessions,
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(manager.Close)

	return manager
}

func TestManagerFourSessions(t *testing.T) {
	manager := newTestSessionManager(t)

	engines := make([]*Engine, 4)

	for i := range engines {
		_, engine, _, _ := enginePair(t)
		engines[i] = engine

		id, err := manager.Add(engine)

		if err != nil {
			t.Fatal(err)
		}

		if id != uint64(i+1) {
			t.Fatalf("unexpected session ID: %d", id)
		}
	}

	status := manager.Status()

	if status.Sessions != 4 ||
		status.Available != 512 ||
		status.Active != 0 {
		t.Fatalf("invalid manager status: %+v", status)
	}

	if _, err := manager.Add(engines[0]); !errors.Is(err, ErrSessionExists) {
		t.Fatalf("duplicate session accepted: %v", err)
	}

	_, extra, _, _ := enginePair(t)

	if _, err := manager.Add(extra); !errors.Is(err, ErrManagerFull) {
		t.Fatalf("capacity limit not enforced: %v", err)
	}

	t.Logf("Managed sessions: %d", status.Sessions)
	t.Logf("Available stream slots: %d", status.Available)
	t.Log("Duplicate session rejected")
	t.Log("Fifth session rejected")
}

func TestManagerCapacitySelection(t *testing.T) {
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

	id, selected, err := manager.Best()

	if err != nil || id != idA || selected != a {
		t.Fatalf("incorrect initial selection: %d %v", id, err)
	}

	stream, err := a.session.Allocate()

	if err != nil {
		t.Fatal(err)
	}

	id, selected, err = manager.Best()

	if err != nil || id != idB || selected != b {
		t.Fatalf("capacity selection failed: %d %v", id, err)
	}

	status := manager.Status()

	if status.Active != 1 ||
		status.Available != 255 {
		t.Fatalf("incorrect capacity accounting: %+v", status)
	}

	a.session.Remove(stream.ID())

	id, selected, err = manager.Best()

	if err != nil || id != idA || selected != a {
		t.Fatalf("capacity recovery failed: %d %v", id, err)
	}

	t.Log("Deterministic initial selection verified")
	t.Log("Highest available capacity selected")
	t.Log("Capacity restored after stream removal")
}

func TestManagerSessionFailureIsolation(t *testing.T) {
	manager := newTestSessionManager(t)

	engines := make([]*Engine, 4)

	for i := range engines {
		_, engine, _, _ := enginePair(t)
		engines[i] = engine

		if _, err := manager.Add(engine); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate failure of one independent transport.
	engines[1].conn.Close()

	select {
	case <-engines[1].Done():
	case <-time.After(3 * time.Second):
		t.Fatal("failed engine did not terminate")
	}

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()

	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		status := manager.Status()

		if status.Sessions == 3 {
			if status.Available != 384 {
				t.Fatalf("invalid remaining capacity: %+v", status)
			}

			break
		}

		select {
		case <-deadline.C:
			t.Fatal("failed session was not removed")
		case <-ticker.C:
		}
	}

	for _, i := range []int{0, 2, 3} {
		if !engineHealthy(engines[i]) {
			t.Fatalf("healthy session %d was affected", i)
		}
	}

	_, selected, err := manager.Best()

	if err != nil || selected == engines[1] {
		t.Fatalf("failed session selected: %v", err)
	}

	_, replacement, _, _ := enginePair(t)

	id, err := manager.Add(replacement)

	if err != nil || id != 5 {
		t.Fatalf("replacement registration failed: %d %v", id, err)
	}

	status := manager.Status()

	if status.Sessions != 4 ||
		status.Available != 512 {
		t.Fatalf("capacity not restored: %+v", status)
	}

	t.Log("Failed session automatically removed")
	t.Log("Three healthy sessions unaffected")
	t.Log("Remaining capacity: 384 stream slots")
	t.Log("Replacement registered successfully")
	t.Log("Restored capacity: 512 stream slots")
}

func TestManagerShutdown(t *testing.T) {
	manager := newTestSessionManager(t)

	engines := make([]*Engine, 4)

	for i := range engines {
		_, engine, _, _ := enginePair(t)
		engines[i] = engine

		if _, err := manager.Add(engine); err != nil {
			t.Fatal(err)
		}
	}

	manager.Close()

	for i, engine := range engines {
		select {
		case <-engine.Done():
		default:
			t.Fatalf("engine %d still running", i)
		}

		if engine.Count() != 0 ||
			engine.Available() != 0 {
			t.Fatalf("engine %d retained resources", i)
		}
	}

	status := manager.Status()

	if !status.Closed ||
		status.Sessions != 0 ||
		status.Active != 0 ||
		status.Available != 0 {
		t.Fatalf("invalid shutdown state: %+v", status)
	}

	if _, _, err := manager.Best(); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("closed manager accepted selection: %v", err)
	}

	_, extra, _, _ := enginePair(t)

	if _, err := manager.Add(extra); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("closed manager accepted engine: %v", err)
	}

	manager.Close()

	t.Log("All four engines terminated")
	t.Log("Manager capacity released")
	t.Log("Closed manager rejects new sessions")
	t.Log("Repeated sequential shutdown is safe")
}

func TestManagerRoleAndEmptyState(t *testing.T) {
	manager := newTestSessionManager(t)

	if _, _, err := manager.Best(); !errors.Is(err, ErrNoAvailableSession) {
		t.Fatalf("unexpected empty manager result: %v", err)
	}

	_, initiator, responder, _ := enginePair(t)

	if _, err := manager.Add(responder); !errors.Is(err, ErrSessionRole) {
		t.Fatalf("responder incorrectly accepted: %v", err)
	}

	id, err := manager.Add(initiator)

	if err != nil {
		t.Fatal(err)
	}

	if !manager.Remove(id) {
		t.Fatal("session removal failed")
	}

	if manager.Remove(id) {
		t.Fatal("duplicate removal succeeded")
	}

	if manager.Status().Sessions != 0 {
		t.Fatal("removed session retained")
	}

	t.Log("Empty manager handled correctly")
	t.Log("Invalid session role rejected")
	t.Log("Explicit session removal verified")
}
