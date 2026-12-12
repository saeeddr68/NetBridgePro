package multiplex

import (
	"context"
	"errors"
	"sync"
	"time"
)

const ReconnectStableDuration = 30 * time.Second

// EngineFactory creates an established engine.
//
// The lifetime context controls the engine lifetime.
// The attempt context limits connection establishment.
//
// Implementations must honor attempt cancellation,
// clean up failed attempts and return a fresh engine.
// Successful engines transfer ownership to the supervisor.
type EngineFactory func(
	lifetime context.Context,
	attempt context.Context,
	slot int,
) (*Engine, error)

type SupervisorConfig struct {
	Sessions       int
	InitialDelay   time.Duration
	MaximumDelay   time.Duration
	DialTimeout    time.Duration
	StableDuration time.Duration
	Jitter         bool
}

func DefaultSupervisorConfig() SupervisorConfig {
	return SupervisorConfig{
		Sessions:       MaxManagedSessions,
		InitialDelay:   ReconnectInitialDelay,
		MaximumDelay:   ReconnectMaximumDelay,
		DialTimeout:    ReconnectDialTimeout,
		StableDuration: ReconnectStableDuration,
		Jitter:         true,
	}
}

type SupervisorSlotStatus struct {
	Security    SecurityStatus
	Heartbeat   *HeartbeatStatus
	Slot        int
	Online      bool
	Connecting  bool
	Attempts    uint64
	Connections uint64
	Disconnects uint64
	Failures    uint64
	NextRetry   time.Time
	ConnectedAt time.Time
	LastError   string
}

type SupervisorStatus struct {
	Desired int
	Online  int
	Closed  bool
	Slots   []SupervisorSlotStatus
}

type ReconnectSupervisor struct {
	telemetryEngines map[int]*Engine
	ctx              context.Context
	cancel           context.CancelFunc
	config           SupervisorConfig
	factory          EngineFactory

	mu     sync.Mutex
	slots  []SupervisorSlotStatus
	closed bool

	workers sync.WaitGroup
	done    chan struct{}
}

func NewReconnectSupervisor(
	parent context.Context,
	config SupervisorConfig,
	factory EngineFactory,
) (*ReconnectSupervisor, error) {
	if parent == nil || factory == nil {
		return nil, errors.New(
			"invalid supervisor parameters",
		)
	}

	if config.Sessions < 1 ||
		config.Sessions > MaxManagedSessions ||
		config.InitialDelay <= 0 ||
		config.MaximumDelay < config.InitialDelay ||
		config.DialTimeout <= 0 ||
		config.StableDuration <= 0 {
		return nil, errors.New(
			"invalid supervisor configuration",
		)
	}

	if err := parent.Err(); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parent)

	s := &ReconnectSupervisor{
		ctx:     ctx,
		cancel:  cancel,
		config:  config,
		factory: factory,
		slots: make(
			[]SupervisorSlotStatus,
			config.Sessions,
		),
		done: make(chan struct{}),
	}

	for i := range s.slots {
		s.slots[i].Slot = i + 1
	}

	s.workers.Add(config.Sessions)

	for i := range s.slots {
		go s.runSlot(i)
	}

	go func() {
		s.workers.Wait()

		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()

		close(s.done)
	}()

	return s, nil
}

func (s *ReconnectSupervisor) update(
	index int,
	fn func(*SupervisorSlotStatus),
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	fn(&s.slots[index])
}

func (s *ReconnectSupervisor) waitRetry(
	index int,
	delay time.Duration,
) bool {
	s.update(index, func(st *SupervisorSlotStatus) {
		st.NextRetry = time.Now().Add(delay)
	})

	defer s.update(
		index,
		func(st *SupervisorSlotStatus) {
			st.NextRetry = time.Time{}
		},
	)

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-s.ctx.Done():
		return false
	case <-timer.C:
		return s.ctx.Err() == nil
	}
}

func (s *ReconnectSupervisor) runSlot(index int) {
	var diag slotDiagnostics
	diag.outageSince = time.Now()
	defer s.workers.Done()

	defer s.update(
		index,
		func(st *SupervisorSlotStatus) {
			delete(s.telemetryEngines, index)
			st.Online = false
			st.Connecting = false
			st.NextRetry = time.Time{}
		},
	)

	backoff, _ := NewReconnectBackoff(
		s.config.InitialDelay,
		s.config.MaximumDelay,
		s.config.Jitter,
	)

	for s.ctx.Err() == nil {
		s.update(index, func(st *SupervisorSlotStatus) {
			st.Attempts++
			st.Connecting = true
		})

		attempt, cancel := context.WithTimeout(
			s.ctx,
			s.config.DialTimeout,
		)

		engine, err := s.factory(
			s.ctx,
			attempt,
			index+1,
		)

		attemptErr := attempt.Err()
		cancel()

		if err == nil && attemptErr != nil {
			err = attemptErr
		}

		if err == nil && !engineHealthy(engine) {
			err = ErrSessionClosed
		}

		s.update(index, func(st *SupervisorSlotStatus) {
			st.Connecting = false
		})

		if err != nil || s.ctx.Err() != nil {
			if engine != nil {
				engine.Close()
				<-engine.Done()
			}

			if s.ctx.Err() != nil {
				return
			}

			s.update(index, func(st *SupervisorSlotStatus) {
				st.Failures++
				st.LastError = err.Error()
			})

			diag.failures++
			diag.report(index+1, "connect_failed", err, 0)

			if !s.waitRetry(index, backoff.Next()) {
				return
			}

			continue
		}

		connectedAt := time.Now()

		s.update(index, func(st *SupervisorSlotStatus) {
			if s.telemetryEngines == nil {
				s.telemetryEngines = make(map[int]*Engine)
			}

			s.telemetryEngines[index] = engine
			st.Online = true
			st.Connecting = false
			st.Connections++
			st.ConnectedAt = connectedAt
			st.LastError = ""
		})
		diag.report(index+1, "connected", nil, 0)
		diag.failures = 0
		diag.outageSince = time.Time{}

		select {
		case <-s.ctx.Done():
			engine.Close()
			<-engine.Done()

		case <-engine.Done():
		}

		uptime := time.Since(connectedAt)
		engineErr := engine.Err()

		s.update(index, func(st *SupervisorSlotStatus) {
			delete(s.telemetryEngines, index)
			st.Online = false

			if s.ctx.Err() == nil {
				st.Disconnects++

				if engineErr != nil {
					st.LastError = engineErr.Error()
				}
			}
		})

		if s.ctx.Err() != nil {
			return
		}

		diag.outageSince = time.Now()
		diag.report(index+1, "disconnected", engineErr, uptime)

		// Briefly connected sessions must not reset
		// the retry delay during repeated failures.
		if uptime >= s.config.StableDuration {
			backoff.Reset()
		}

		if !s.waitRetry(index, backoff.Next()) {
			return
		}
	}
}

func (s *ReconnectSupervisor) Status() SupervisorStatus {
	s.mu.Lock()
	defer s.mu.Unlock()

	status := SupervisorStatus{
		Desired: s.config.Sessions,
		Closed:  s.closed,
		Slots: append(
			[]SupervisorSlotStatus(nil),
			s.slots...,
		),
	}

	for index := range status.Slots {
		slot := &status.Slots[index]

		if slot.Online {
			status.Online++

			if engine := s.telemetryEngines[index]; engine != nil {
				heartbeat := engine.HeartbeatStatus()
				slot.Heartbeat = &heartbeat
				slot.Security = engine.SecurityStatus()
			}
		}
	}

	return status
}

func (s *ReconnectSupervisor) Done() <-chan struct{} {
	return s.done
}

func (s *ReconnectSupervisor) Close() {
	s.cancel()
	<-s.done
}
