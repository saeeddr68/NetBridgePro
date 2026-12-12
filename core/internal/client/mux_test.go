package client

import (
	"context"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/mvpconfig"
)

func TestMuxClientInvalidConfiguration(t *testing.T) {
	cases := []*mvpconfig.Config{
		nil,
		{Role: "server", Mode: mvpconfig.ModeMux},
		{Role: "client", Mode: mvpconfig.ModeLegacy},
		{Role: "client", Mode: mvpconfig.ModeMux},
	}

	for i, cfg := range cases {
		if _, err := NewMux(cfg); err == nil {
			t.Fatalf("invalid configuration %d accepted", i)
		}
	}
}

func TestMuxClientInitialStatus(t *testing.T) {
	c := &MuxClient{}
	status := c.Status()

	if status.Desired != multiplex.MaxManagedSessions {
		t.Fatal("incorrect desired session count")
	}

	if status.Online != 0 {
		t.Fatal("unexpected online sessions")
	}

	if err := c.Run(nil); err == nil {
		t.Fatal("nil context accepted")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestMuxClientRetryAndShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	acceptDone := make(chan struct{})

	go func() {
		defer close(acceptDone)

		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	defer func() {
		listener.Close()
		<-acceptDone
	}()

	c := &MuxClient{
		remote: listener.Addr().String(),
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- c.Run(ctx)
	}()

	deadline := time.Now().Add(6 * time.Second)

	for {
		status := c.Status()
		ready := len(status.Slots) ==
			multiplex.MaxManagedSessions

		for _, slot := range status.Slots {
			if slot.Attempts < 2 || slot.Failures < 2 {
				ready = false
			}
		}

		if ready {
			if status.Online != 0 {
				t.Fatal("unauthenticated session accepted")
			}

			t.Log("All four slots retried failed connections")
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("retry timeout: %+v", status)
		}

		time.Sleep(10 * time.Millisecond)
	}

	if err := c.Run(ctx); err == nil {
		t.Fatal("duplicate Run accepted")
	}

	t.Log("Concurrent Run rejected")

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client shutdown timeout")
	}

	status := c.Status()

	if !status.Closed || status.Online != 0 {
		t.Fatalf("invalid shutdown status: %+v", status)
	}

	for _, slot := range status.Slots {
		if slot.Online || slot.Connecting {
			t.Fatal("slot remained active")
		}
	}

	c.mu.Lock()
	running := c.running
	c.mu.Unlock()

	if running {
		t.Fatal("running state not cleared")
	}

	t.Log("All supervisor slots terminated")
}
