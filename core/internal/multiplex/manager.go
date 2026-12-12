package multiplex

import (
	"errors"
	"sync"
)

const MaxManagedSessions = 4

var (
	ErrManagerClosed = errors.New(
		"session manager closed",
	)

	ErrManagerFull = errors.New(
		"session manager capacity reached",
	)

	ErrSessionExists = errors.New(
		"session already managed",
	)

	ErrNoAvailableSession = errors.New(
		"no available session",
	)
)

type ManagedSessionStatus struct {
	Security  SecurityStatus
	ID        uint64
	Active    int
	Available int
	Heartbeat HeartbeatStatus
}

type ManagerStatus struct {
	Sessions  int
	Active    int
	Available int
	Closed    bool
	Details   []ManagedSessionStatus
}

type SessionManager struct {
	mu        sync.Mutex
	sessions  map[uint64]*Engine
	reserved  map[uint64]int
	retiring  map[*Engine]struct{}
	limit     int
	nextID    uint64
	closed    bool
	done      chan struct{}
	watchers  sync.WaitGroup
	removals  sync.WaitGroup
	closeOnce sync.Once
}

func NewSessionManager(
	limit int,
) (*SessionManager, error) {
	if limit < 1 || limit > MaxManagedSessions {
		return nil, errors.New(
			"invalid managed session limit",
		)
	}

	return &SessionManager{
		sessions: make(map[uint64]*Engine),
		retiring: make(map[*Engine]struct{}),
		limit:    limit,
		nextID:   1,
		done:     make(chan struct{}),
	}, nil
}

func engineHealthy(e *Engine) bool {
	if e == nil || e.session.ctx.Err() != nil {
		return false
	}

	select {
	case <-e.Done():
		return false
	default:
		return e.HeartbeatStatus().Healthy
	}
}

// Add transfers engine ownership to the manager
// only after successful registration.
func (m *SessionManager) Add(
	engine *Engine,
) (uint64, error) {
	if engine == nil {
		return 0, errors.New("engine required")
	}

	if !engine.session.initiator {
		return 0, ErrSessionRole
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return 0, ErrManagerClosed
	}

	if !engineHealthy(engine) {
		return 0, ErrSessionClosed
	}

	for _, existing := range m.sessions {
		if existing == engine {
			return 0, ErrSessionExists
		}
	}

	if _, exists := m.retiring[engine]; exists {
		return 0, ErrSessionExists
	}

	if len(m.sessions)+len(m.retiring) >= m.limit {
		return 0, ErrManagerFull
	}

	if m.nextID == 0 {
		return 0, errors.New(
			"managed session ID exhausted",
		)
	}

	id := m.nextID
	m.nextID++

	m.sessions[id] = engine

	m.watchers.Add(1)
	go m.watch(id, engine)

	return id, nil
}

func (m *SessionManager) watch(
	id uint64,
	engine *Engine,
) {
	defer m.watchers.Done()

	select {
	case <-engine.Done():
		m.mu.Lock()

		if m.sessions[id] == engine {
			delete(m.sessions, id)
			delete(m.reserved, id)
		}

		m.mu.Unlock()

	case <-m.done:
		return
	}
}

// selectLocked selects an eligible engine using
// capacity, reservations and heartbeat measurements.
// The caller must hold the manager mutex.
func (m *SessionManager) selectLocked() (
	uint64, *Engine, error,
) {
	var storage [MaxManagedSessions]balanceCandidate
	candidates := storage[:0]

	for id, engine := range m.sessions {
		if engine == nil || engine.session.ctx.Err() != nil {
			continue
		}

		select {
		case <-engine.Done():
			continue
		default:
		}

		available := engine.Available()
		heartbeat := engine.HeartbeatStatus()

		if !heartbeat.Healthy {
			continue
		}

		candidates = append(
			candidates,
			balanceCandidate{
				ID:        id,
				Available: available,
				Reserved:  m.reserved[id],
				Heartbeat: heartbeat,
			},
		)
	}

	selected, ok := chooseBalanceCandidate(candidates)

	if !ok {
		return 0, nil, ErrNoAvailableSession
	}

	return selected.ID, m.sessions[selected.ID], nil
}

// Best returns an admission-aware capacity snapshot.
// It does not reserve or allocate a stream.
func (m *SessionManager) Best() (
	uint64, *Engine, error,
) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return 0, nil, ErrManagerClosed
	}

	return m.selectLocked()
}

func (m *SessionManager) Status() ManagerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	status := ManagerStatus{
		Sessions: len(m.sessions),
		Closed:   m.closed,
		Details: make(
			[]ManagedSessionStatus,
			0,
			len(m.sessions),
		),
	}

	for id, engine := range m.sessions {
		active := engine.Count()
		available := 0

		if engineHealthy(engine) {
			available = engine.Available()
		}

		status.Active += active
		status.Available += available

		status.Details = append(
			status.Details,
			ManagedSessionStatus{
				ID:        id,
				Active:    active,
				Available: available,
				Heartbeat: engine.HeartbeatStatus(),
				Security:  engine.SecurityStatus(),
			},
		)
	}

	return status
}

func (m *SessionManager) Remove(id uint64) bool {
	m.mu.Lock()

	if m.closed {
		m.mu.Unlock()
		return false
	}

	engine, ok := m.sessions[id]

	if !ok {
		m.mu.Unlock()
		return false
	}

	m.removals.Add(1)

	m.retiring[engine] = struct{}{}

	delete(m.sessions, id)
	delete(m.reserved, id)

	m.mu.Unlock()

	defer m.removals.Done()

	engine.Close()
	<-engine.Done()

	m.mu.Lock()
	delete(m.retiring, engine)
	m.mu.Unlock()

	return true
}

func (m *SessionManager) Done() <-chan struct{} {
	return m.done
}

func (m *SessionManager) Close() {
	m.closeOnce.Do(func() {
		m.mu.Lock()

		m.closed = true

		engines := make(
			[]*Engine,
			0,
			len(m.sessions),
		)

		for id, engine := range m.sessions {
			engines = append(engines, engine)
			delete(m.sessions, id)
		}

		clear(m.reserved)

		m.mu.Unlock()

		for _, engine := range engines {
			engine.Close()
			<-engine.Done()
		}

		m.removals.Wait()
		m.watchers.Wait()

		close(m.done)
	})
}
