package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/protocol"
	"netbridgepro/internal/registry"
	"netbridgepro/internal/security"
	"netbridgepro/internal/session"
)

const (
	DefaultPerNode       = 64
	DefaultTotalSessions = 256
	MaxConnections       = 320
)

type Server struct {
	endpoint *session.Endpoint
	mappings []mvpconfig.Mapping
	jobs     map[string]chan forwardJob
	registry *registry.Registry
	listen   string
	mu       sync.Mutex
	started  bool
}

func New(c *mvpconfig.Config) (*Server, error) {
	if c == nil || c.Role != "server" {
		return nil, fmt.Errorf("server configuration required")
	}

	endpoint, err := session.NewEndpoint(c)
	if err != nil {
		return nil, err
	}

	var nodes []string

	for _, node := range c.Nodes {
		if node.Enabled {
			nodes = append(nodes, node.ID)
		}
	}

	reg, err := registry.New(
		nodes,
		DefaultPerNode,
		DefaultTotalSessions,
	)

	if err != nil {
		return nil, err
	}

	jobs := make(map[string]chan forwardJob)
	for _, id := range nodes {
		jobs[id] = make(chan forwardJob)
	}
	return &Server{
		mappings: append([]mvpconfig.Mapping(nil), c.Mappings...),
		jobs:     jobs,
		endpoint: endpoint,
		registry: reg,
		listen:   c.Listen,
	}, nil
}

func (s *Server) Snapshot() []registry.NodeStatus {
	return s.registry.Snapshot()
}

func (s *Server) Counts() (int, int) {
	return s.registry.Counts()
}

func (s *Server) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context required")
	}
	return s.runForwarding(ctx)
}

func (s *Server) Serve(
	ctx context.Context,
	listener net.Listener,
) error {
	if ctx == nil || listener == nil {
		return fmt.Errorf("context and listener required")
	}

	s.mu.Lock()

	if s.started {
		s.mu.Unlock()
		return fmt.Errorf("server already started")
	}

	s.started = true
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)

	var wg sync.WaitGroup

	stop := context.AfterFunc(ctx, func() {
		listener.Close()
	})

	defer func() {
		cancel()
		listener.Close()
		stop()
		s.registry.Close()
		wg.Wait()
	}()

	slots := make(chan struct{}, MaxConnections)

	for {
		raw, err := listener.Accept()

		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			if errors.Is(err, net.ErrClosed) {
				return err
			}

			return fmt.Errorf("accept: %w", err)
		}

		select {
		case slots <- struct{}{}:
		default:
			raw.Close()
			continue
		}

		wg.Add(1)

		go func(conn net.Conn) {
			defer wg.Done()
			defer func() { <-slots }()

			s.handle(ctx, conn)
		}(raw)
	}
}

func (s *Server) handle(
	ctx context.Context,
	raw net.Conn,
) {
	defer raw.Close()

	authenticated, err := s.endpoint.Establish(ctx, raw)

	if err != nil {
		return
	}

	if err := s.registry.Register(authenticated); err != nil {
		return
	}

	defer s.registry.Remove(
		authenticated.NodeID,
		authenticated.ID,
	)

	stop := context.AfterFunc(ctx, func() {
		raw.Close()
	})
	defer stop()

	if err := authenticated.Conn.SetReadDeadline(
		time.Now().Add(10 * time.Second),
	); err != nil {
		return
	}

	first, err := protocol.ReadFrame(authenticated.Conn)
	if err != nil {
		return
	}

	if err := authenticated.Conn.SetReadDeadline(time.Time{}); err != nil {
		return
	}

	if first.Type == protocol.TypeOpen &&
		first.StreamID == 1 &&
		string(first.Payload) == workerMarker {
		s.serveWorker(ctx, authenticated.Conn, authenticated.NodeID)
		return
	}

	managed, err := security.NewManagedConnection(
		ctx,
		authenticated.Conn,
		security.DefaultConnectionOptions(),
	)

	if err != nil {
		return
	}

	defer func() {
		managed.Close()
		<-managed.Stopped()
	}()

	serveControlFirst(managed, &first)
}

func serveControl(conn *security.ManagedConnection) {
	serveControlFirst(conn, nil)
}

func serveControlFirst(conn *security.ManagedConnection, first *protocol.Frame) {
	for {
		var frame protocol.Frame
		var err error
		if first != nil {
			frame = *first
			first = nil
		} else {
			frame, err = protocol.ReadFrame(conn)
		}

		if err != nil {
			return
		}

		switch frame.Type {
		case protocol.TypePing:
			if len(frame.Payload) > 32 {
				return
			}

			err := protocol.WriteFrame(
				conn,
				protocol.Frame{
					Type:    protocol.TypePong,
					Payload: frame.Payload,
				},
			)

			if err != nil {
				return
			}

		case protocol.TypeGoAway:
			return

		default:
			return
		}
	}
}
