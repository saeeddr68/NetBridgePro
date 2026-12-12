package main

import (
	"context"
	"testing"
	"time"
)

func TestControlHeartbeatPolicy(t *testing.T) {
	if controlHeartbeatInterval <= 0 ||
		controlHeartbeatTimeout <
			3*controlHeartbeatInterval {
		t.Fatal("invalid heartbeat policy")
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	d := &controlDuplex{ctx: ctx}

	done := make(chan struct{})

	go func() {
		d.heartbeatLoop()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("heartbeat worker did not stop")
	}
}
