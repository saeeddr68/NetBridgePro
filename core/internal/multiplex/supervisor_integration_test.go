package multiplex

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

type integrationEnginePair struct {
	id      uint64
	iran    *Engine
	foreign *Engine
}

type supervisorIntegrationFixture struct {
	manager *SessionManager
	target  string

	mu      sync.Mutex
	pairs   map[int]integrationEnginePair
	all     []integrationEnginePair
	created int

	retryGate chan struct{}
	gateOnce  sync.Once
}

func (f *supervisorIntegrationFixture) allowRecovery() {
	f.gateOnce.Do(func() {
		close(f.retryGate)
	})
}

func (f *supervisorIntegrationFixture) create(
	lifetime context.Context,
	attempt context.Context,
	slot int,
) (*Engine, error) {
	if err := attempt.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	_, replacement := f.pairs[slot]
	f.mu.Unlock()

	if replacement {
		select {
		case <-attempt.Done():
			return nil, attempt.Err()
		case <-f.retryGate:
		}
	}

	if err := attempt.Err(); err != nil {
		return nil, err
	}

	left, right := net.Pipe()

	iran, err := NewEngine(
		lifetime,
		left,
		MaxStreamsPerSession,
		true,
		nil,
	)

	if err != nil {
		left.Close()
		right.Close()
		return nil, err
	}

	foreign, err := NewEngine(
		lifetime,
		right,
		MaxStreamsPerSession,
		false,
		map[string]string{
			"tcp-main": f.target,
		},
	)

	if err != nil {
		right.Close()
		iran.Close()
		<-iran.Done()
		return nil, err
	}

	id, err := f.manager.Add(iran)

	if err != nil {
		iran.Close()
		foreign.Close()

		<-iran.Done()
		<-foreign.Done()

		return nil, err
	}

	pair := integrationEnginePair{
		id:      id,
		iran:    iran,
		foreign: foreign,
	}

	f.mu.Lock()

	f.pairs[slot] = pair
	f.all = append(f.all, pair)
	f.created++

	f.mu.Unlock()

	return foreign, nil
}

func (f *supervisorIntegrationFixture) snapshot() (
	map[int]integrationEnginePair, int,
) {
	f.mu.Lock()
	defer f.mu.Unlock()

	result := make(map[int]integrationEnginePair)

	for slot, pair := range f.pairs {
		result[slot] = pair
	}

	return result, f.created
}

func waitIntegrationCondition(
	t *testing.T,
	condition func() bool,
) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		if condition() {
			return
		}

		if time.Now().After(deadline) {
			t.Fatal("integration condition timed out")
		}

		time.Sleep(time.Millisecond)
	}
}

func newSupervisorIntegration(
	t *testing.T,
) (*ReconnectSupervisor, *supervisorIntegrationFixture) {
	t.Helper()

	manager, err := NewSessionManager(4)

	if err != nil {
		t.Fatal(err)
	}

	f := &supervisorIntegrationFixture{
		manager:   manager,
		target:    "127.0.0.1:9090",
		pairs:     make(map[int]integrationEnginePair),
		retryGate: make(chan struct{}),
	}

	config := DefaultSupervisorConfig()

	config.InitialDelay = 20 * time.Millisecond
	config.MaximumDelay = 100 * time.Millisecond
	config.DialTimeout = 10 * time.Second
	config.Jitter = false

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		f.create,
	)

	if err != nil {
		manager.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		supervisor.Close()
		manager.Close()
	})

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 4 &&
			manager.Status().Sessions == 4 &&
			manager.AdmissionAvailable() == 512
	})

	return supervisor, f
}

func TestSupervisorIntegrationStartup(t *testing.T) {
	supervisor, f := newSupervisorIntegration(t)

	pairs, created := f.snapshot()

	if len(pairs) != 4 || created != 4 {
		t.Fatal("incorrect initial pair count")
	}

	ids := make(map[uint64]bool)
	engines := make(map[*Engine]bool)

	for _, pair := range pairs {
		if pair.id == 0 || ids[pair.id] {
			t.Fatal("duplicate manager session ID")
		}

		ids[pair.id] = true

		for _, engine := range []*Engine{
			pair.iran, pair.foreign,
		} {
			if engines[engine] ||
				!engineHealthy(engine) {
				t.Fatal("invalid engine state")
			}

			engines[engine] = true
		}

		if !pair.iran.session.initiator ||
			pair.foreign.session.initiator {
			t.Fatal("incorrect engine roles")
		}
	}

	if len(engines) != 8 {
		t.Fatal("expected eight independent engines")
	}

	t.Log("Four paired transports established")
	t.Log("Eight independent engines verified")
	t.Log("Iran manager capacity: 512 streams")

	supervisor.Close()
	f.manager.Close()

	for engine := range engines {
		select {
		case <-engine.Done():
		default:
			t.Fatal("engine still running")
		}
	}

	if f.manager.AdmissionAvailable() != 0 ||
		supervisor.Status().Online != 0 {
		t.Fatal("shutdown retained active capacity")
	}

	t.Log("All eight engines terminated")
}

func TestSupervisorIntegrationSingleRecovery(
	t *testing.T,
) {
	supervisor, f := newSupervisorIntegration(t)

	before, _ := f.snapshot()

	failed := before[2]

	if err := failed.foreign.conn.Close(); err != nil {
		t.Fatal(err)
	}

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 3 &&
			f.manager.Status().Sessions == 3 &&
			f.manager.AdmissionAvailable() == 384
	})

	t.Log("One transport interrupted")
	t.Log("Three sessions remain available")
	t.Log("Remaining capacity: 384 streams")

	for i := 0; i < 384; i++ {
		reservation, err := f.manager.Reserve()

		if err != nil {
			t.Fatal(err)
		}

		id := reservation.ID()
		reservation.Release()

		if id == failed.id {
			t.Fatal("failed session selected")
		}
	}

	f.allowRecovery()

	waitIntegrationCondition(t, func() bool {
		status := supervisor.Status()

		return status.Online == 4 &&
			status.Slots[1].Connections == 2 &&
			f.manager.Status().Sessions == 4 &&
			f.manager.AdmissionAvailable() == 512
	})

	after, created := f.snapshot()

	if created != 5 {
		t.Fatalf("unexpected pair count: %d", created)
	}

	replacement := after[2]

	if replacement.id == failed.id ||
		replacement.iran == failed.iran ||
		replacement.foreign == failed.foreign {
		t.Fatal("failed session was not replaced")
	}

	for _, slot := range []int{1, 3, 4} {
		if before[slot] != after[slot] {
			t.Fatalf("healthy slot %d replaced", slot)
		}

		if !engineHealthy(after[slot].iran) ||
			!engineHealthy(after[slot].foreign) {
			t.Fatalf("healthy slot %d interrupted", slot)
		}
	}

	for _, engine := range []*Engine{
		failed.iran, failed.foreign,
	} {
		select {
		case <-engine.Done():
		default:
			t.Fatal("old engine still running")
		}
	}

	t.Log("Exactly one replacement pair created")
	t.Log("Replacement has a fresh manager ID")
	t.Log("Other three engine pairs preserved")
	t.Log("Both failed engines terminated")
	t.Log("Full capacity restored: 512 streams")
}
