package server

import (
	"context"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/session"
	"netbridgepro/internal/trafficstats"
)

const (
	MuxMaxConnections        = 320
	MuxMaxTotalSessions      = 256
	MuxAuthenticationTimeout = 10 * time.Second
)

type MuxNodeStatus struct {
	NodeID             string
	Manager            multiplex.ManagerStatus
	Reserved           int
	AdmissionAvailable int
}

// MuxServer owns independent session managers
// for authenticated and enabled nodes.
type MuxServer struct {
	traffic  trafficstats.Counters
	endpoint *session.Endpoint
	listen   string
	mappings []mvpconfig.Mapping
	managers map[string]*multiplex.SessionManager

	mu      sync.Mutex
	started bool
}

func NewMux(c *mvpconfig.Config) (*MuxServer, error) {
	if c == nil || c.Role != "server" {
		return nil, fmt.Errorf("server configuration required")
	}

	if c.EffectiveMode() != mvpconfig.ModeMux {
		return nil, fmt.Errorf("MUX configuration required")
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}

	enabled := 0

	for _, node := range c.Nodes {
		if node.Enabled {
			enabled++
		}
	}

	if enabled == 0 {
		return nil, fmt.Errorf("enabled node required")
	}

	if enabled*multiplex.MaxManagedSessions >
		MuxMaxTotalSessions {
		return nil, fmt.Errorf("MUX total session capacity exceeded")
	}

	endpoint, err := session.NewMuxEndpoint(c)

	if err != nil {
		return nil, err
	}

	managers := make(
		map[string]*multiplex.SessionManager,
		enabled,
	)

	for _, node := range c.Nodes {
		if !node.Enabled {
			continue
		}

		manager, err := multiplex.NewSessionManager(
			multiplex.MaxManagedSessions,
		)

		if err != nil {
			for _, existing := range managers {
				existing.Close()
			}
			return nil, err
		}

		managers[node.ID] = manager
	}

	mappings := make(
		[]mvpconfig.Mapping, 0, len(c.Mappings),
	)

	for _, mapping := range c.Mappings {
		if _, ok := managers[mapping.NodeID]; ok {
			mappings = append(mappings, mapping)
		}
	}

	return &MuxServer{
		endpoint: endpoint,
		listen:   c.Listen,
		mappings: mappings,
		managers: managers,
	}, nil
}

// Snapshot returns independent status for each enabled node.
func (s *MuxServer) Snapshot() []MuxNodeStatus {
	result := make(
		[]MuxNodeStatus, 0, len(s.managers),
	)

	for id, manager := range s.managers {
		result = append(result, MuxNodeStatus{
			NodeID:             id,
			Manager:            manager.Status(),
			Reserved:           manager.Reserved(),
			AdmissionAvailable: manager.AdmissionAvailable(),
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].NodeID < result[j].NodeID
	})

	return result
}

// Serve owns listener after successful startup.
// A server instance supports one serving lifetime.
func (s *MuxServer) Serve(
	ctx context.Context,
	listener net.Listener,
) error {
	if ctx == nil || listener == nil {
		return fmt.Errorf("context and listener required")
	}

	if err := s.claimMuxStartup(); err != nil {
		return err
	}

	return s.serveMuxTunnel(ctx, listener)
}

func (s *MuxServer) claimMuxStartup() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started {
		return fmt.Errorf("MUX server already started")
	}

	s.started = true
	return nil
}

func (s *MuxServer) serveMuxTunnel(
	ctx context.Context,
	listener net.Listener,
) error {

	lifetime, cancel := context.WithCancel(ctx)

	var workers sync.WaitGroup

	stop := context.AfterFunc(lifetime, func() {
		listener.Close()
	})

	defer func() {
		cancel()
		listener.Close()
		stop()

		for _, manager := range s.managers {
			manager.Close()
		}

		workers.Wait()
	}()

	slots := make(chan struct{}, MuxMaxConnections)

	for {
		raw, err := listener.Accept()

		if err != nil {
			if lifetime.Err() != nil {
				return nil
			}

			return fmt.Errorf("MUX tunnel accept: %w", err)
		}

		if lifetime.Err() != nil {
			raw.Close()
			return nil
		}

		select {
		case slots <- struct{}{}:
		default:
			raw.Close()
			continue
		}

		workers.Add(1)

		go func(conn net.Conn) {
			defer workers.Done()
			defer func() { <-slots }()

			s.handleMux(lifetime, conn)
		}(raw)
	}
}

func (s *MuxServer) handleMux(
	lifetime context.Context,
	raw net.Conn,
) {
	defer raw.Close()

	attempt, cancel := context.WithTimeout(
		lifetime, MuxAuthenticationTimeout,
	)

	secure, err := multiplex.EstablishSecureEngine(
		lifetime,
		attempt,
		s.endpoint,
		raw,
		multiplex.MaxStreamsPerSession,
		nil,
	)

	cancel()

	if err != nil {
		return
	}

	defer func() {
		secure.Close()
		<-secure.Done()
	}()

	manager, ok := s.managers[secure.NodeID()]

	if !ok || lifetime.Err() != nil {
		return
	}

	id, err := manager.Add(secure.Engine)

	if err != nil {
		return
	}

	defer manager.Remove(id)

	select {
	case <-secure.Done():
	case <-lifetime.Done():
	}
}

// TrafficStatus returns lifetime local relay counters.
func (s *MuxServer) TrafficStatus() trafficstats.Snapshot {
	return s.traffic.Snapshot()
}
