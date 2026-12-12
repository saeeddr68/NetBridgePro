package multiplex

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

type supervisorTestFactory struct {
	mu      sync.Mutex
	engines map[int]*Engine
	peers   []net.Conn
	all     []*Engine
	created int
}

func (f *supervisorTestFactory) create(
	lifetime context.Context,
	attempt context.Context,
	slot int,
) (*Engine, error) {
	if err := attempt.Err(); err != nil {
		return nil, err
	}

	left, right := net.Pipe()

	engine, err := NewEngine(
		lifetime,
		left,
		MaxStreamsPerSession,
		false,
		map[string]string{
			"tcp-main": "127.0.0.1:9090",
		},
	)

	if err != nil {
		left.Close()
		right.Close()
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.engines[slot] = engine
	f.peers = append(f.peers, right)
	f.all = append(f.all, engine)
	f.created++

	return engine, nil
}

func (f *supervisorTestFactory) snapshot() (
	map[int]*Engine, int,
) {
	f.mu.Lock()
	defer f.mu.Unlock()

	result := make(map[int]*Engine)

	for slot, engine := range f.engines {
		result[slot] = engine
	}

	return result, f.created
}

func waitSupervisorState(
	t *testing.T,
	supervisor *ReconnectSupervisor,
	condition func(SupervisorStatus) bool,
) SupervisorStatus {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		status := supervisor.Status()

		if condition(status) {
			return status
		}

		if time.Now().After(deadline) {
			t.Fatalf(
				"supervisor state timeout: %+v",
				status,
			)
		}

		time.Sleep(time.Millisecond)
	}
}

func newTestSupervisor(
	t *testing.T,
) (*ReconnectSupervisor, *supervisorTestFactory) {
	t.Helper()

	factory := &supervisorTestFactory{
		engines: make(map[int]*Engine),
	}

	config := DefaultSupervisorConfig()

	config.InitialDelay = 20 * time.Millisecond
	config.MaximumDelay = 100 * time.Millisecond
	config.DialTimeout = time.Second
	config.Jitter = false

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

func TestSupervisorFourSessions(t *testing.T) {
	supervisor, factory := newTestSupervisor(t)

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 4
		},
	)

	engines, created := factory.snapshot()

	if len(engines) != 4 || created != 4 {
		t.Fatal("unexpected engine count")
	}

	for _, slot := range status.Slots {
		if slot.Attempts != 1 ||
			slot.Connections != 1 ||
			slot.Disconnects != 0 ||
			slot.Failures != 0 {
			t.Fatalf("invalid slot state: %+v", slot)
		}
	}

	t.Log("Four independent sessions established")
	t.Log("Exactly one engine per slot")
}

func TestSupervisorSingleRecovery(t *testing.T) {
	supervisor, factory := newTestSupervisor(t)

	waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 4
		},
	)

	before, _ := factory.snapshot()

	if err := before[2].conn.Close(); err != nil {
		t.Fatal(err)
	}

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 4 &&
				st.Slots[1].Connections == 2
		},
	)

	after, created := factory.snapshot()

	if created != 5 || before[2] == after[2] {
		t.Fatal("replacement engine not created")
	}

	if status.Slots[1].Disconnects != 1 {
		t.Fatal("disconnect not recorded")
	}

	for _, slot := range []int{1, 3, 4} {
		if before[slot] != after[slot] {
			t.Fatalf(
				"healthy slot %d was replaced",
				slot,
			)
		}

		if !engineHealthy(after[slot]) {
			t.Fatalf(
				"healthy slot %d was interrupted",
				slot,
			)
		}
	}

	select {
	case <-before[2].Done():
	default:
		t.Fatal("old engine still running")
	}

	t.Log("Failed session automatically replaced")
	t.Log("Other three sessions preserved")
	t.Log("Exactly one replacement created")
}

func TestSupervisorAllSessionsRecovery(t *testing.T) {
	supervisor, factory := newTestSupervisor(t)

	waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 4
		},
	)

	before, _ := factory.snapshot()

	var wg sync.WaitGroup

	for _, engine := range before {
		wg.Add(1)

		go func(e *Engine) {
			defer wg.Done()
			e.conn.Close()
		}(engine)
	}

	wg.Wait()

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			if st.Online != 4 {
				return false
			}

			for _, slot := range st.Slots {
				if slot.Connections != 2 {
					return false
				}
			}

			return true
		},
	)

	after, created := factory.snapshot()

	if created != 8 {
		t.Fatalf(
			"expected 8 total engines, got %d",
			created,
		)
	}

	for slot, old := range before {
		if old == after[slot] {
			t.Fatalf("slot %d not replaced", slot)
		}

		select {
		case <-old.Done():
		default:
			t.Fatal("old engine still running")
		}
	}

	for _, slot := range status.Slots {
		if slot.Disconnects != 1 ||
			slot.Attempts != 2 {
			t.Fatalf(
				"unexpected recovery state: %+v",
				slot,
			)
		}
	}

	t.Log("All four transports interrupted")
	t.Log("All four sessions automatically restored")
	t.Log("No duplicate replacement engines")
}

func TestSupervisorCleanShutdown(t *testing.T) {
	supervisor, factory := newTestSupervisor(t)

	waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 4
		},
	)

	supervisor.Close()
	supervisor.Close()

	status := supervisor.Status()

	if !status.Closed || status.Online != 0 {
		t.Fatalf(
			"invalid shutdown state: %+v",
			status,
		)
	}

	select {
	case <-supervisor.Done():
	default:
		t.Fatal("supervisor did not finish")
	}

	factory.mu.Lock()
	defer factory.mu.Unlock()

	for _, engine := range factory.all {
		select {
		case <-engine.Done():
		default:
			t.Fatal("engine still running")
		}
	}

	if factory.created != 4 {
		t.Fatal("unexpected reconnect during shutdown")
	}

	t.Log("All four engines terminated")
	t.Log("All reconnect workers stopped")
	t.Log("Repeated Close safely handled")
}
