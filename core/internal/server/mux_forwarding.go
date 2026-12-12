package server

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/mvpconfig"
)

const (
	MuxMaxPublicConnections = 512
	MuxPublicOpenTimeout    = 10 * time.Second
)

type muxPublicBinding struct {
	listener net.Listener
	mapping  mvpconfig.Mapping
	manager  *multiplex.SessionManager
}

// Run binds all required listeners before starting
// the multiplex forwarding runtime.
func (s *MuxServer) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("context required")
	}

	if ctx.Err() != nil {
		return nil
	}

	tunnel, err := net.Listen("tcp", s.listen)

	if err != nil {
		return fmt.Errorf("MUX tunnel listen: %w", err)
	}

	defer tunnel.Close()

	bindings := make(
		[]muxPublicBinding, 0, len(s.mappings),
	)

	defer func() {
		for _, binding := range bindings {
			binding.listener.Close()
		}
	}()

	for _, mapping := range s.mappings {
		manager, ok := s.managers[mapping.NodeID]

		if !ok {
			continue
		}

		if mapping.Protocol != "tcp" {
			return fmt.Errorf("MUX requires TCP mappings")
		}

		listener, err := net.Listen(
			"tcp", mapping.Listen,
		)

		if err != nil {
			return fmt.Errorf(
				"MUX mapping %s: %w",
				mapping.Name, err,
			)
		}

		bindings = append(bindings, muxPublicBinding{
			listener: listener,
			mapping:  mapping,
			manager:  manager,
		})
	}

	if err := s.claimMuxStartup(); err != nil {
		return err
	}

	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()

	var workers sync.WaitGroup

	slots := make(
		chan struct{}, MuxMaxPublicConnections,
	)

	failures := make(
		chan error, len(bindings)+1,
	)

	workers.Add(1)

	go func() {
		defer workers.Done()
		failures <- s.serveMuxTunnel(lifetime, tunnel)
	}()

	for _, binding := range bindings {
		workers.Add(1)

		go func(b muxPublicBinding) {
			defer workers.Done()

			err := s.serveMuxPublic(
				lifetime, b, slots, cancel,
			)

			if err != nil {
				failures <- err
			}
		}(binding)
	}

	var result error

	select {
	case <-ctx.Done():
	case result = <-failures:
	}

	cancel()
	tunnel.Close()

	for _, binding := range bindings {
		binding.listener.Close()
	}

	workers.Wait()

	for {
		select {
		case err := <-failures:
			if result == nil && err != nil {
				result = err
			}
		default:
			return result
		}
	}
}

func (s *MuxServer) serveMuxPublic(
	ctx context.Context,
	binding muxPublicBinding,
	slots chan struct{},
	cancel context.CancelFunc,
) error {
	var workers sync.WaitGroup

	stop := context.AfterFunc(ctx, func() {
		binding.listener.Close()
	})

	defer func() {
		stop()
		binding.listener.Close()
		workers.Wait()
	}()

	for {
		conn, err := binding.listener.Accept()

		if err != nil {
			if ctx.Err() != nil {
				return nil
			}

			cancel()

			return fmt.Errorf(
				"MUX public accept %s: %w",
				binding.mapping.Name, err,
			)
		}

		if ctx.Err() != nil {
			conn.Close()
			return nil
		}

		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}

		workers.Add(1)

		go func(local net.Conn) {
			defer workers.Done()
			defer func() { <-slots }()
			defer local.Close()

			s.forwardMuxPublic(
				ctx, binding, local,
			)
		}(conn)
	}
}

func (s *MuxServer) forwardMuxPublic(
	ctx context.Context,
	binding muxPublicBinding,
	local net.Conn,
) {
	stop := context.AfterFunc(ctx, func() {
		local.Close()
	})

	defer stop()

	attempt, cancel := context.WithTimeout(
		ctx, MuxPublicOpenTimeout,
	)

	stream, err := binding.manager.Open(
		attempt, binding.mapping.Name,
	)

	cancel()

	if err != nil {
		return
	}

	if ctx.Err() != nil {
		stream.Close()
		return
	}

	_ = s.traffic.Track(local, func(conn net.Conn) error {
		return stream.Relay(conn)
	})
}
