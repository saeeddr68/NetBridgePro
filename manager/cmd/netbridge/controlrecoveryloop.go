package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

type controlRecoveryAction func(context.Context) error

type controlRecoveryStatus struct {
	Attempts    uint64
	Successes   uint64
	Failures    uint64
	LastAttempt time.Time
	LastSuccess time.Time
	LastError   string
	Running     bool
}

type controlRecoveryLoop struct {
	mu         sync.Mutex
	status     controlRecoveryStatus
	supervisor *controlSessionSupervisor
	recover    controlRecoveryAction
	interval   time.Duration
	timeout    time.Duration
}

func newControlRecoveryLoop(
	supervisor *controlSessionSupervisor,
	recover controlRecoveryAction,
	interval, timeout time.Duration,
) (*controlRecoveryLoop, error) {
	if supervisor == nil ||
		recover == nil ||
		interval <= 0 ||
		timeout <= 0 ||
		interval > time.Minute ||
		timeout > 5*time.Minute {
		return nil, errors.New(
			"invalid recovery settings",
		)
	}

	return &controlRecoveryLoop{
		supervisor: supervisor,
		recover:    recover,
		interval:   interval,
		timeout:    timeout,
	}, nil
}

func (r *controlRecoveryLoop) Status() controlRecoveryStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *controlRecoveryLoop) attempt(
	ctx context.Context,
) {
	if ctx.Err() != nil ||
		!r.supervisor.Connected() {
		return
	}

	r.mu.Lock()
	r.status.Attempts++
	r.status.LastAttempt = time.Now().UTC()
	r.mu.Unlock()

	operation, cancel := context.WithTimeout(
		ctx, r.timeout,
	)

	err := r.recover(operation)
	cancel()

	r.mu.Lock()
	defer r.mu.Unlock()

	if err != nil {
		r.status.Failures++

		// Avoid exposing internal configuration details.
		r.status.LastError = "recovery incomplete"
		return
	}

	r.status.Successes++
	r.status.LastSuccess = time.Now().UTC()
	r.status.LastError = ""
}

func (r *controlRecoveryLoop) Run(
	ctx context.Context,
) error {
	r.mu.Lock()

	if r.status.Running {
		r.mu.Unlock()
		return errors.New(
			"recovery loop already running",
		)
	}

	r.status.Running = true
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.status.Running = false
		r.mu.Unlock()
	}()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		r.attempt(ctx)

		if err := controlSessionPause(
			ctx, r.interval,
		); err != nil {
			return err
		}
	}
}

func newControlCoordinatorRecovery(
	coordinator *controlDecisionCoordinator,
	supervisor *controlSessionSupervisor,
	localForeign controlParticipant,
	interval, timeout time.Duration,
) (*controlRecoveryLoop, error) {
	if coordinator == nil ||
		supervisor == nil ||
		localForeign == nil {
		return nil, errors.New(
			"invalid coordinator recovery settings",
		)
	}

	remoteIran, err := newControlDuplexPeer(
		supervisor,
	)

	if err != nil {
		return nil, err
	}

	return newControlRecoveryLoop(
		supervisor,
		func(ctx context.Context) error {
			return coordinator.Recover(
				ctx, remoteIran, localForeign,
			)
		},
		interval,
		timeout,
	)
}
