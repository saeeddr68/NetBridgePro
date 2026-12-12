package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/session"
	"netbridgepro/internal/trafficstats"
)

// MuxClient manages independent authenticated multiplex sessions.
type MuxClient struct {
	traffic  trafficstats.Counters
	endpoint *session.Endpoint
	remote   string
	targets  map[string]string

	mu         sync.Mutex
	running    bool
	supervisor *multiplex.ReconnectSupervisor
}

func NewMux(c *mvpconfig.Config) (*MuxClient, error) {
	if c == nil || c.Role != "client" {
		return nil, fmt.Errorf("client configuration required")
	}

	if c.EffectiveMode() != mvpconfig.ModeMux {
		return nil, fmt.Errorf("MUX configuration required")
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}

	endpoint, err := session.NewMuxEndpoint(c)
	if err != nil {
		return nil, err
	}

	targets := make(map[string]string, len(c.Mappings))

	for _, mapping := range c.Mappings {
		targets[mapping.Name] = mapping.Target
	}

	return &MuxClient{
		endpoint: endpoint,
		remote:   c.Remote,
		targets:  targets,
	}, nil
}

func (c *MuxClient) Status() multiplex.SupervisorStatus {
	c.mu.Lock()
	supervisor := c.supervisor
	c.mu.Unlock()

	if supervisor == nil {
		return multiplex.SupervisorStatus{
			Desired: multiplex.MaxManagedSessions,
		}
	}

	return supervisor.Status()
}

// Run blocks until the client and its relay workers terminate.
func (c *MuxClient) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context required")
	}

	c.mu.Lock()

	if c.running {
		c.mu.Unlock()
		return fmt.Errorf("MUX client already running")
	}

	c.running = true
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()
	}()

	if ctx.Err() != nil {
		return nil
	}

	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()

	var workers sync.WaitGroup

	factory := func(
		lifetime context.Context,
		attempt context.Context,
		slot int,
	) (*multiplex.Engine, error) {
		dialer := net.Dialer{
			Timeout:   DialTimeout,
			KeepAlive: 30 * time.Second,
		}

		raw, err := dialer.DialContext(
			attempt, "tcp", c.remote,
		)
		if err != nil {
			return nil, err
		}

		secure, err := multiplex.EstablishSecureEngine(
			lifetime,
			attempt,
			c.endpoint,
			raw,
			multiplex.MaxStreamsPerSession,
			c.targets,
		)

		if err != nil {
			return nil, err
		}

		workers.Add(1)

		go func() {
			defer workers.Done()
			c.serveEngine(lifetime, secure.Engine)
		}()

		return secure.Engine, nil
	}

	supervisor, err := multiplex.NewReconnectSupervisor(
		lifetime,
		multiplex.DefaultSupervisorConfig(),
		factory,
	)

	if err != nil {
		if lifetime.Err() != nil {
			return nil
		}
		return err
	}

	c.mu.Lock()
	c.supervisor = supervisor
	c.mu.Unlock()

	<-supervisor.Done()

	cancel()
	supervisor.Close()
	workers.Wait()

	return nil
}

// serveEngine owns the accepted local connections.
func (c *MuxClient) serveEngine(
	ctx context.Context,
	engine *multiplex.Engine,
) {
	var relays sync.WaitGroup

	defer func() {
		engine.Close()
		<-engine.Done()
		relays.Wait()
	}()

	for ctx.Err() == nil {
		accepted, err := engine.Accept(ctx)

		if err != nil {
			if ctx.Err() != nil {
				return
			}

			select {
			case <-engine.Done():
				return
			default:
			}

			// An individual stream may have been reset
			// while waiting for acceptance.
			if errors.Is(err, multiplex.ErrStreamClosed) {
				continue
			}

			return
		}

		relays.Add(1)

		go func(a multiplex.AcceptedStream) {
			defer relays.Done()
			defer a.Conn.Close()

			_ = c.traffic.Track(a.Conn, func(local net.Conn) error {
				return engine.Relay(a.Stream, local)
			})
		}(accepted)
	}
}

// TrafficStatus returns lifetime local relay counters.
func (c *MuxClient) TrafficStatus() trafficstats.Snapshot {
	return c.traffic.Snapshot()
}
