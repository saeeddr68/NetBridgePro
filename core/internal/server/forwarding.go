package server

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"netbridgepro/internal/forward"
	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/protocol"
)

const workerMarker = "worker-v1"

type forwardJob struct {
	conn net.Conn
	name string
	done chan struct{}
}

func (s *Server) runForwarding(
	ctx context.Context,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	tunnel, err := net.Listen("tcp", s.listen)
	if err != nil {
		return err
	}
	defer tunnel.Close()

	type binding struct {
		listener net.Listener
		mapping  mvpconfig.Mapping
	}

	var bindings []binding

	defer func() {
		for _, b := range bindings {
			b.listener.Close()
		}
	}()

	for _, m := range s.mappings {
		if m.Protocol != "tcp" {
			return fmt.Errorf("UDP forwarding not implemented")
		}

		if _, ok := s.jobs[m.NodeID]; !ok {
			continue
		}

		listener, err := net.Listen("tcp", m.Listen)
		if err != nil {
			return fmt.Errorf("mapping %s: %w", m.Name, err)
		}

		bindings = append(bindings, binding{listener, m})
	}

	var wg sync.WaitGroup

	slots := make(chan struct{}, 128)
	failures := make(chan error, len(bindings)+1)

	for _, b := range bindings {
		b := b

		wg.Add(1)

		go func() {
			defer wg.Done()

			stop := context.AfterFunc(ctx, func() {
				b.listener.Close()
			})
			defer stop()

			for {
				conn, err := b.listener.Accept()
				if err != nil {
					if ctx.Err() == nil {
						failures <- err
					}
					return
				}

				select {
				case slots <- struct{}{}:
				default:
					conn.Close()
					continue
				}

				wg.Add(1)

				go func(conn net.Conn) {
					defer wg.Done()
					defer func() { <-slots }()
					defer conn.Close()

					job := forwardJob{
						conn: conn,
						name: b.mapping.Name,
						done: make(chan struct{}),
					}

					timer := time.NewTimer(10 * time.Second)
					defer timer.Stop()

					select {
					case s.jobs[b.mapping.NodeID] <- job:
					case <-timer.C:
						return
					case <-ctx.Done():
						return
					}

					select {
					case <-job.done:
					case <-ctx.Done():
					}
				}(conn)
			}
		}()
	}

	wg.Add(1)

	go func() {
		defer wg.Done()
		failures <- s.Serve(ctx, tunnel)
	}()

	var result error

	select {
	case <-ctx.Done():
	case result = <-failures:
	}

	cancel()
	tunnel.Close()

	for _, b := range bindings {
		b.listener.Close()
	}

	wg.Wait()
	return result
}

func (s *Server) serveWorker(
	ctx context.Context,
	conn net.Conn,
	nodeID string,
) {
	jobs, ok := s.jobs[nodeID]
	if !ok {
		return
	}

	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()

	var job forwardJob

	select {
	case job = <-jobs:
	case <-timer.C:
		return
	case <-ctx.Done():
		return
	}

	defer close(job.done)
	defer job.conn.Close()

	if err := conn.SetDeadline(
		time.Now().Add(10 * time.Second),
	); err != nil {
		return
	}

	err := protocol.WriteFrame(conn, protocol.Frame{
		Type:     protocol.TypeOpen,
		StreamID: 1,
		Payload:  []byte(job.name),
	})
	if err != nil {
		return
	}

	ack, err := protocol.ReadFrame(conn)

	if err != nil ||
		ack.Type != protocol.TypeOpen ||
		ack.StreamID != 1 ||
		len(ack.Payload) != 0 {
		return
	}

	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}

	_ = forward.Relay(ctx, job.conn, conn, 1)
}
