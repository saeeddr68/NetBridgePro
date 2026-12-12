package multiplex

// Reservation represents a temporary admission slot.
// It is consumed by allocation or released on abandonment.
type Reservation struct {
	manager  *SessionManager
	id       uint64
	engine   *Engine
	finished bool // protected by manager.mu
}

func (r *Reservation) ID() uint64 {
	return r.id
}

func (r *Reservation) Engine() *Engine {
	return r.engine
}

func (r *Reservation) releaseLocked() {
	if r.finished {
		return
	}

	r.finished = true
	m := r.manager

	if m.sessions[r.id] != r.engine {
		return
	}

	count := m.reserved[r.id]

	if count <= 1 {
		delete(m.reserved, r.id)
	} else {
		m.reserved[r.id] = count - 1
	}
}

func (r *Reservation) Release() {
	m := r.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	r.releaseLocked()
}

// allocate atomically transfers a reservation to a stream.
// No network operation is performed under the manager lock.
func (r *Reservation) allocate() (*Stream, error) {
	m := r.manager
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		r.releaseLocked()
		return nil, ErrManagerClosed
	}

	if r.finished ||
		m.sessions[r.id] != r.engine ||
		!engineHealthy(r.engine) ||
		m.reserved[r.id] <= 0 {
		r.releaseLocked()
		return nil, ErrSessionClosed
	}

	stream, err := r.engine.session.Allocate()
	r.releaseLocked()

	return stream, err
}

// Reserve atomically selects an engine and reserves
// one admission slot without performing network I/O.
func (m *SessionManager) Reserve() (
	*Reservation, error,
) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrManagerClosed
	}

	if m.reserved == nil {
		m.reserved = make(map[uint64]int)
	}

	// Remove reservation counters belonging to
	// sessions that are no longer registered.
	for id := range m.reserved {
		if _, ok := m.sessions[id]; !ok {
			delete(m.reserved, id)
		}
	}

	selectedID, selected, err := m.selectLocked()

	if err != nil {
		return nil, err
	}

	m.reserved[selectedID]++

	return &Reservation{
		manager: m,
		id:      selectedID,
		engine:  selected,
	}, nil
}

func (m *SessionManager) Reserved() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return 0
	}

	total := 0

	for id, count := range m.reserved {
		if engine, ok := m.sessions[id]; ok &&
			engineHealthy(engine) {
			total += count
		}
	}

	return total
}

func (m *SessionManager) AdmissionAvailable() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return 0
	}

	total := 0

	for id, engine := range m.sessions {
		if !engineHealthy(engine) {
			continue
		}

		available := engine.Available() -
			m.reserved[id]

		if available > 0 {
			total += available
		}
	}

	return total
}
