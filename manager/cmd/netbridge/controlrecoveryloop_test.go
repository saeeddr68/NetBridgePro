package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func controlRecoveryWait(
	t *testing.T,
	ctx context.Context,
	condition func() bool,
) {
	t.Helper()

	for !condition() {
		if err := controlSessionPause(
			ctx, 5*time.Millisecond,
		); err != nil {
			t.Fatal("recovery condition timed out")
		}
	}
}

func TestControlRecoveryLoopValidation(t *testing.T) {
	if _, err := newControlRecoveryLoop(
		nil, nil, time.Second, time.Second,
	); err == nil {
		t.Fatal("invalid recovery settings accepted")
	}

	if _, err := newControlCoordinatorRecovery(
		nil, nil, nil,
		time.Second, time.Second,
	); err == nil {
		t.Fatal("invalid coordinator accepted")
	}
}

func TestControlRecoveryLoopReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	var calls atomic.Int32

	recovery, err := newControlRecoveryLoop(
		supervisor,
		func(context.Context) error {
			if calls.Add(1) == 1 {
				return errors.New("temporary failure")
			}

			return nil
		},
		10*time.Millisecond,
		time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}

	finished := make(chan error, 1)

	go func() {
		finished <- recovery.Run(ctx)
	}()

	controlRecoveryWait(
		t, ctx,
		func() bool {
			return recovery.Status().Running
		},
	)

	if calls.Load() != 0 {
		t.Fatal("recovery executed while offline")
	}

	first := newControlSessionMock()

	if _, err := supervisor.Attach(first); err != nil {
		t.Fatal(err)
	}

	controlRecoveryWait(
		t, ctx,
		func() bool {
			status := recovery.Status()
			return status.Failures >= 1 &&
				status.Successes >= 1
		},
	)

	first.Close()

	controlRecoveryWait(
		t, ctx,
		func() bool {
			return !supervisor.Connected()
		},
	)

	time.Sleep(30 * time.Millisecond)
	before := calls.Load()
	time.Sleep(30 * time.Millisecond)

	if calls.Load() != before {
		t.Fatal("offline recovery continued")
	}

	second := newControlSessionMock()

	if _, err := supervisor.Attach(second); err != nil {
		t.Fatal(err)
	}

	controlRecoveryWait(
		t, ctx,
		func() bool {
			return calls.Load() > before
		},
	)

	cancel()

	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("recovery failed to stop")
	}

	if recovery.Status().Running {
		t.Fatal("recovery still running")
	}
}

func TestControlRecoveryLoopSingleWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	recovery, err := newControlRecoveryLoop(
		supervisor,
		func(context.Context) error {
			return nil
		},
		10*time.Millisecond,
		time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}

	finished := make(chan error, 1)

	go func() {
		finished <- recovery.Run(ctx)
	}()

	controlRecoveryWait(
		t, ctx,
		func() bool {
			return recovery.Status().Running
		},
	)

	if err := recovery.Run(ctx); err == nil {
		t.Fatal("duplicate recovery worker accepted")
	}

	cancel()

	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("worker shutdown timed out")
	}
}

func TestControlRecoveryLoopTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	if _, err := supervisor.Attach(
		newControlSessionMock(),
	); err != nil {
		t.Fatal(err)
	}

	recovery, err := newControlRecoveryLoop(
		supervisor,
		func(operation context.Context) error {
			<-operation.Done()
			return operation.Err()
		},
		time.Second,
		20*time.Millisecond,
	)
	if err != nil {
		t.Fatal(err)
	}

	recovery.attempt(ctx)

	status := recovery.Status()

	if status.Attempts != 1 ||
		status.Failures != 1 ||
		status.Successes != 0 {
		t.Fatal("timeout not recorded correctly")
	}

	if status.LastError == "" {
		t.Fatal("missing failure status")
	}
}

func TestControlRecoveryLoopCoordinator(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	if _, err := supervisor.Attach(
		newControlSessionMock(),
	); err != nil {
		t.Fatal(err)
	}

	coordinator := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	foreign := testDurableParticipant(
		t, "Client", &participantBackendTest{},
	)

	recovery, err := newControlCoordinatorRecovery(
		coordinator,
		supervisor,
		foreign,
		time.Second,
		time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}

	recovery.attempt(ctx)

	status := recovery.Status()

	if status.Successes != 1 ||
		status.Failures != 0 {
		t.Fatal("empty journal recovery failed")
	}
}
