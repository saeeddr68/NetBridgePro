package registry

import (
	"errors"
	"sort"
	"sync"
	"time"

	"netbridgepro/internal/security"
	"netbridgepro/internal/session"
)

const (
	MaxNodes           = 128
	MaxSessionsPerNode = 64
	MaxTotalSessions   = 2048
)

var (
	ErrInvalidSession   = errors.New("invalid session")
	ErrUnknownNode      = errors.New("unknown or disabled node")
	ErrDuplicateSession = errors.New("duplicate session")
	ErrCapacity         = errors.New("registry capacity reached")
	ErrClosed           = errors.New("registry closed")
)

type entry struct {
	session     *session.Session
	connectedAt time.Time
}

type NodeStatus struct {
	NodeID      string
	Sessions    int
	ConnectedAt time.Time
}

type Registry struct {
	mu         sync.RWMutex
	allowed    map[string]struct{}
	nodes      map[string]map[security.SessionID]entry
	ids        map[security.SessionID]string
	closed     bool
	perNode    int
	totalLimit int
}

func New(
	allowed []string,
	perNode int,
	totalLimit int,
) (*Registry, error) {
	if len(allowed) < 1 ||
		len(allowed) > MaxNodes ||
		perNode < 1 ||
		perNode > MaxSessionsPerNode ||
		totalLimit < 1 ||
		totalLimit > MaxTotalSessions {
		return nil, ErrCapacity
	}

	r := &Registry{
		allowed:    make(map[string]struct{}),
		nodes:      make(map[string]map[security.SessionID]entry),
		ids:        make(map[security.SessionID]string),
		perNode:    perNode,
		totalLimit: totalLimit,
	}

	for _, id := range allowed {
		if id == "" {
			return nil, ErrUnknownNode
		}

		if _, exists := r.allowed[id]; exists {
			return nil, ErrUnknownNode
		}

		r.allowed[id] = struct{}{}
	}

	return r, nil
}

func (r *Registry) Register(s *session.Session) error {
	if s == nil || s.Conn == nil ||
		s.NodeID == "" ||
		s.ID == (security.SessionID{}) {
		return ErrInvalidSession
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return ErrClosed
	}

	if _, ok := r.allowed[s.NodeID]; !ok {
		return ErrUnknownNode
	}

	if _, ok := r.ids[s.ID]; ok {
		return ErrDuplicateSession
	}

	if len(r.ids) >= r.totalLimit {
		return ErrCapacity
	}

	group := r.nodes[s.NodeID]

	if len(group) >= r.perNode {
		return ErrCapacity
	}

	if group == nil {
		group = make(map[security.SessionID]entry)
		r.nodes[s.NodeID] = group
	}

	group[s.ID] = entry{
		session:     s,
		connectedAt: time.Now(),
	}

	r.ids[s.ID] = s.NodeID

	return nil
}

func (r *Registry) Remove(
	nodeID string,
	id security.SessionID,
) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	group := r.nodes[nodeID]

	if _, ok := group[id]; !ok {
		return false
	}

	delete(group, id)
	delete(r.ids, id)

	if len(group) == 0 {
		delete(r.nodes, nodeID)
	}

	return true
}

func (r *Registry) Counts() (int, int) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return len(r.nodes), len(r.ids)
}

func (r *Registry) Snapshot() []NodeStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]NodeStatus, 0, len(r.nodes))

	for nodeID, group := range r.nodes {
		status := NodeStatus{
			NodeID:   nodeID,
			Sessions: len(group),
		}

		for _, item := range group {
			if status.ConnectedAt.IsZero() ||
				item.connectedAt.Before(status.ConnectedAt) {
				status.ConnectedAt = item.connectedAt
			}
		}

		result = append(result, status)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].NodeID < result[j].NodeID
	})

	return result
}

func (r *Registry) Close() {
	r.mu.Lock()

	if r.closed {
		r.mu.Unlock()
		return
	}

	r.closed = true

	connections := make([]*session.Session, 0, len(r.ids))

	for _, group := range r.nodes {
		for _, item := range group {
			connections = append(connections, item.session)
		}
	}

	r.nodes = nil
	r.ids = nil

	r.mu.Unlock()

	for _, s := range connections {
		s.Conn.NetConn().Close()
	}
}
