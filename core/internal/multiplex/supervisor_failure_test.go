package multiplex

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func failureTestConfig() SupervisorConfig {
	config := DefaultSupervisorConfig()
	config.Sessions = 1
	config.InitialDelay = 20 * time.Millisecond
	config.MaximumDelay = 80 * time.Millisecond
	config.DialTimeout = 100 * time.Millisecond
	config.Jitter = false
	return config
}

func TestSupervisorFailedDialRecovery(t *testing.T) {
	config := failureTestConfig()

	factory := &supervisorTestFactory{
		engines: make(map[int]*Engine),
	}

	var attempts atomic.Int32

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		func(
			lifetime context.Context,
			attempt context.Context,
			slot int,
		) (*Engine, error) {
			if attempts.Add(1) <= 3 {
				return nil, errors.New(
					"simulated endpoint unavailable",
				)
			}

			return factory.create(
				lifetime, attempt, slot,
			)
		},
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

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 1
		},
	)

	slot := status.Slots[0]

	if slot.Attempts != 4 ||
		slot.Failures != 3 ||
		slot.Connections != 1 {
		t.Fatalf("unexpected recovery: %+v", slot)
	}

	if slot.LastError != "" ||
		!slot.NextRetry.IsZero() {
		t.Fatal("stale failure state retained")
	}

	t.Log("Three failed attempts recorded")
	t.Log("Fourth attempt recovered successfully")
}

func TestSupervisorRetryRateLimit(t *testing.T) {
	config := failureTestConfig()

	timestamps := make(chan time.Time, 16)

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		func(
			lifetime context.Context,
			attempt context.Context,
			slot int,
		) (*Engine, error) {
			select {
			case timestamps <- time.Now():
			case <-attempt.Done():
				return nil, attempt.Err()
			}

			return nil, errors.New("offline")
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer supervisor.Close()

	samples := make([]time.Time, 5)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	for i := range samples {
		select {
		case samples[i] = <-timestamps:
		case <-timer.C:
			t.Fatal("retry sampling timed out")
		}
	}

	minimum := []time.Duration{
		20 * time.Millisecond,
		40 * time.Millisecond,
		80 * time.Millisecond,
		80 * time.Millisecond,
	}

	for i, want := range minimum {
		got := samples[i+1].Sub(samples[i])

		if got < want {
			t.Fatalf(
				"retry %d too early: %v < %v",
				i+1, got, want,
			)
		}

		t.Logf("Retry interval %d: %v", i+1, got)
	}

	t.Log("Exponential retry rate limit verified")
}

func TestSupervisorDialTimeout(t *testing.T) {
	config := failureTestConfig()
	config.DialTimeout = 30 * time.Millisecond
	config.InitialDelay = time.Second
	config.MaximumDelay = time.Second

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		func(
			lifetime context.Context,
			attempt context.Context,
			slot int,
		) (*Engine, error) {
			<-attempt.Done()
			return nil, attempt.Err()
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer supervisor.Close()

	status := waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Slots[0].Failures == 1 &&
				!st.Slots[0].NextRetry.IsZero()
		},
	)

	if status.Slots[0].LastError !=
		context.DeadlineExceeded.Error() {
		t.Fatal("incorrect timeout error")
	}

	t.Log("Connection deadline enforced")
}

func TestSupervisorCloseDuringDial(t *testing.T) {
	config := failureTestConfig()
	config.Sessions = 4
	config.DialTimeout = 30 * time.Second

	started := make(chan struct{}, 4)

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		func(
			lifetime context.Context,
			attempt context.Context,
			slot int,
		) (*Engine, error) {
			started <- struct{}{}
			<-attempt.Done()
			return nil, attempt.Err()
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer supervisor.Close()

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	for i := 0; i < 4; i++ {
		select {
		case <-started:
		case <-timer.C:
			t.Fatal("dial workers did not start")
		}
	}

	finished := make(chan struct{})

	go func() {
		supervisor.Close()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown blocked during dial")
	}

	status := supervisor.Status()

	if !status.Closed || status.Online != 0 {
		t.Fatal("invalid shutdown state")
	}

	for _, slot := range status.Slots {
		if slot.Connecting || slot.Online ||
			slot.Attempts != 1 {
			t.Fatalf("invalid slot: %+v", slot)
		}
	}

	t.Log("Four pending dial attempts cancelled")
	t.Log("Shutdown did not wait for dial timeout")
}

func TestSupervisorCloseDuringBackoff(t *testing.T) {
	config := failureTestConfig()
	config.InitialDelay = 30 * time.Second
	config.MaximumDelay = 30 * time.Second

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		func(
			lifetime context.Context,
			attempt context.Context,
			slot int,
		) (*Engine, error) {
			return nil, errors.New("offline")
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer supervisor.Close()

	waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return !st.Slots[0].NextRetry.IsZero()
		},
	)

	finished := make(chan struct{})

	go func() {
		supervisor.Close()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown blocked during backoff")
	}

	slot := supervisor.Status().Slots[0]

	if slot.Attempts != 1 ||
		!slot.NextRetry.IsZero() {
		t.Fatal("retry state retained")
	}

	t.Log("30-second retry wait cancelled immediately")
}

func TestSupervisorConcurrentClose(t *testing.T) {
	supervisor, _ := newTestSupervisor(t)

	waitSupervisorState(
		t,
		supervisor,
		func(st SupervisorStatus) bool {
			return st.Online == 4
		},
	)

	var wg sync.WaitGroup

	for i := 0; i < 64; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			supervisor.Close()
		}()
	}

	finished := make(chan struct{})

	go func() {
		wg.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent Close timed out")
	}

	if !supervisor.Status().Closed {
		t.Fatal("supervisor still running")
	}

	t.Log("64 concurrent Close calls completed")
}

func TestReconnectBackoffOddLimit(t *testing.T) {
	b, err := NewReconnectBackoff(
		2*time.Nanosecond,
		5*time.Nanosecond,
		false,
	)

	if err != nil {
		t.Fatal(err)
	}

	expected := []time.Duration{2, 4, 5, 5}

	for _, want := range expected {
		if got := b.Next(); got != want {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}
