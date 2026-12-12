package server

import (
	"context"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/mvpconfig"
)

func newMuxTestServer(t *testing.T) *MuxServer {
	t.Helper()

	managers := make(
		map[string]*multiplex.SessionManager,
	)

	for _, id := range []string{"node-01", "node-02"} {
		manager, err := multiplex.NewSessionManager(
			multiplex.MaxManagedSessions,
		)

		if err != nil {
			t.Fatal(err)
		}

		managers[id] = manager
		t.Cleanup(manager.Close)
	}

	return &MuxServer{
		managers: managers,
	}
}

func TestMuxServerInvalidConfiguration(t *testing.T) {
	cases := []*mvpconfig.Config{
		nil,
		{Role: "client", Mode: mvpconfig.ModeMux},
		{Role: "server", Mode: mvpconfig.ModeLegacy},
		{Role: "server", Mode: mvpconfig.ModeMux},
	}

	for i, cfg := range cases {
		if _, err := NewMux(cfg); err == nil {
			t.Fatalf("invalid configuration %d accepted", i)
		}
	}
}

func TestMuxServerNodeIsolation(t *testing.T) {
	s := newMuxTestServer(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	var engines []*multiplex.Engine

	for _, id := range []string{"node-01", "node-02"} {
		for i := 0; i < multiplex.MaxManagedSessions; i++ {
			local, peer := net.Pipe()

			t.Cleanup(func() {
				local.Close()
				peer.Close()
			})

			engine, err := multiplex.NewEngine(
				ctx,
				local,
				multiplex.MaxStreamsPerSession,
				true,
				nil,
			)

			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				engine.Close()
				<-engine.Done()
			})

			if _, err := s.managers[id].Add(engine); err != nil {
				t.Fatal(err)
			}

			engines = append(engines, engine)
		}
	}

	status := s.Snapshot()

	if len(status) != 2 {
		t.Fatal("incorrect node count")
	}

	expected := multiplex.MaxManagedSessions *
		multiplex.MaxStreamsPerSession

	for i, node := range status {
		if node.NodeID != []string{"node-01", "node-02"}[i] {
			t.Fatal("incorrect node ordering")
		}

		if node.Manager.Sessions != multiplex.MaxManagedSessions ||
			node.AdmissionAvailable != expected {
			t.Fatalf("incorrect node capacity: %+v", node)
		}
	}

	t.Log("Both nodes have independent session capacity")

	local, peer := net.Pipe()
	defer peer.Close()
	defer local.Close()

	extra, err := multiplex.NewEngine(
		ctx,
		local,
		multiplex.MaxStreamsPerSession,
		true,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		extra.Close()
		<-extra.Done()
	}()

	if _, err := s.managers["node-01"].Add(extra); err != multiplex.ErrManagerFull {
		t.Fatalf("expected capacity rejection: %v", err)
	}

	t.Log("Fifth session rejected")

	engines[0].Close()
	<-engines[0].Done()

	deadline := time.Now().Add(3 * time.Second)

	for {
		status = s.Snapshot()

		if status[0].Manager.Sessions ==
			multiplex.MaxManagedSessions-1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("failed session was not removed")
		}

		time.Sleep(time.Millisecond)
	}

	if status[1].Manager.Sessions !=
		multiplex.MaxManagedSessions ||
		status[1].AdmissionAvailable != expected {
		t.Fatal("failure affected another node")
	}

	t.Log("Session failure isolated to its own node")

	s.managers["node-01"].Close()

	status = s.Snapshot()

	if !status[0].Manager.Closed ||
		status[0].Manager.Sessions != 0 ||
		status[1].Manager.Closed ||
		status[1].Manager.Sessions !=
			multiplex.MaxManagedSessions {
		t.Fatal("node shutdown isolation failed")
	}

	t.Log("Node shutdown preserved the other node")
}

func TestMuxServerServeShutdown(t *testing.T) {
	s := newMuxTestServer(t)

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)

	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- s.Serve(ctx, listener)
	}()

	deadline := time.Now().Add(3 * time.Second)

	for {
		s.mu.Lock()
		started := s.started
		s.mu.Unlock()

		if started {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("server startup timeout")
		}

		time.Sleep(time.Millisecond)
	}

	conn, err := net.DialTimeout(
		"tcp",
		listener.Addr().String(),
		time.Second,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer conn.Close()

	if err := conn.SetReadDeadline(
		time.Now().Add(3 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	var data [1]byte

	n, err := conn.Read(data[:])

	if n != 0 || err == nil {
		t.Fatal("invalid connection was not rejected")
	}

	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("connection rejection timed out")
	}

	t.Log("Invalid endpoint connection rejected")

	for _, node := range s.Snapshot() {
		if node.Manager.Sessions != 0 {
			t.Fatal("unauthenticated session registered")
		}
	}

	second, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)

	if err != nil {
		t.Fatal(err)
	}

	defer second.Close()

	if err := s.Serve(ctx, second); err == nil {
		t.Fatal("duplicate Serve accepted")
	}

	t.Log("Duplicate server startup rejected")

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server shutdown timeout")
	}

	for _, node := range s.Snapshot() {
		if !node.Manager.Closed ||
			node.Manager.Sessions != 0 {
			t.Fatal("manager remained active")
		}
	}

	t.Log("All node managers closed")
}
