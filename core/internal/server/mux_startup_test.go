package server

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"netbridgepro/internal/mvpconfig"
)

func muxStartupListener(t *testing.T) net.Listener {
	t.Helper()

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		listener.Close()
	})

	return listener
}

func TestMuxStartupPortConflict(t *testing.T) {
	s := newMuxTestServer(t)

	tunnel := muxStartupListener(t)
	public := muxStartupListener(t)

	s.listen = tunnel.Addr().String()

	s.mappings = []mvpconfig.Mapping{
		{
			Name:     "tcp-main",
			NodeID:   "node-01",
			Protocol: "tcp",
			Listen:   public.Addr().String(),
			Target:   "127.0.0.1:9090",
		},
	}

	tunnel.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	err := s.Run(ctx)

	if err == nil ||
		!strings.Contains(err.Error(), "MUX mapping") {
		t.Fatalf("Expected public port conflict: %v", err)
	}

	t.Log("Public port conflict correctly rejected")

	released, err := net.Listen("tcp", s.listen)

	if err != nil {
		t.Fatalf("Tunnel listener leaked: %v", err)
	}

	released.Close()

	t.Log("Tunnel port released after startup failure")

	s.mu.Lock()
	started := s.started
	s.mu.Unlock()

	if started {
		t.Fatal("Failed startup consumed server lifetime")
	}

	for _, node := range s.Snapshot() {
		if node.Manager.Closed {
			t.Fatal("Failed startup closed node manager")
		}
	}

	t.Log("Server remains available for retry")
}

func TestMuxStartupDuplicateRun(t *testing.T) {
	s := newMuxTestServer(t)

	tunnel := muxStartupListener(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- s.Serve(ctx, tunnel)
	}()

	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Original server shutdown timed out")
		}
	}()

	for {
		s.mu.Lock()
		started := s.started
		s.mu.Unlock()

		if started {
			break
		}

		select {
		case <-ctx.Done():
			t.Fatal("Server startup timed out")
		case <-time.After(time.Millisecond):
		}
	}

	candidate := muxStartupListener(t)

	s.listen = candidate.Addr().String()

	candidate.Close()

	err := s.Run(ctx)

	if err == nil ||
		!strings.Contains(err.Error(), "already started") {
		t.Fatalf("Duplicate runtime not rejected: %v", err)
	}

	t.Log("Duplicate runtime correctly rejected")

	released, err := net.Listen("tcp", s.listen)

	if err != nil {
		t.Fatalf("Duplicate runtime leaked listener: %v", err)
	}

	released.Close()

	for _, node := range s.Snapshot() {
		if node.Manager.Closed {
			t.Fatal("Duplicate startup affected original server")
		}
	}

	t.Log("Original server managers preserved")

	conn, err := net.DialTimeout(
		"tcp", tunnel.Addr().String(),
		time.Second,
	)

	if err != nil {
		t.Fatalf("Original listener unavailable: %v", err)
	}

	conn.Close()

	t.Log("Original listener remains available")
}
