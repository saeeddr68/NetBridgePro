package multiplex

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func newHeartbeatRuntimeTestEngine(
	t *testing.T,
) (*Engine, net.Conn) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		45*time.Second,
	)

	left, right := net.Pipe()

	engine, err := NewEngine(
		ctx,
		left,
		MaxStreamsPerSession,
		true,
		nil,
	)

	if err != nil {
		cancel()
		left.Close()
		right.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		cancel()
		right.Close()
		engine.Close()
	})

	return engine, right
}

func TestAutomaticHeartbeatHealthy(t *testing.T) {
	engine, peer := newHeartbeatRuntimeTestEngine(t)

	peerDone := make(chan struct{})

	go func() {
		defer close(peerDone)

		for {
			frame, err := protocol.ReadFrame(peer)
			if err != nil {
				return
			}

			pong, err := HeartbeatReply(frame)
			if err != nil {
				return
			}

			if err := protocol.WriteFrame(peer, pong); err != nil {
				return
			}
		}
	}()

	timer := time.NewTimer(
		HeartbeatInterval + 5*time.Second,
	)
	defer timer.Stop()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		status := engine.HeartbeatStatus()

		if status.Received >= 1 &&
			status.Healthy &&
			!status.Pending &&
			status.Misses == 0 {

			t.Log("Automatic Ping/Pong verified")
			t.Logf("Sent: %d", status.Sent)
			t.Logf("Received: %d", status.Received)
			t.Logf("RTT: %v", status.RTT)

			engine.Close()

			select {
			case <-peerDone:
			case <-time.After(3 * time.Second):
				t.Fatal("peer goroutine did not terminate")
			}

			return
		}

		select {
		case <-engine.Done():
			t.Fatalf(
				"healthy engine terminated: %v",
				engine.Err(),
			)

		case <-timer.C:
			t.Fatalf(
				"automatic heartbeat not received: %+v",
				status,
			)

		case <-ticker.C:
		}
	}
}

func TestAutomaticHeartbeatMissingPong(t *testing.T) {
	engine, peer := newHeartbeatRuntimeTestEngine(t)

	peerDone := make(chan struct{})

	go func() {
		defer close(peerDone)

		// Read every Ping but deliberately never reply.
		for {
			if _, err := protocol.ReadFrame(peer); err != nil {
				return
			}
		}
	}()

	started := time.Now()

	select {
	case <-engine.Done():

	case <-time.After(35 * time.Second):
		t.Fatal("unresponsive session was not closed")
	}

	if !errors.Is(engine.Err(), ErrHeartbeatTimeout) {
		t.Fatalf(
			"incorrect failure cause: %v",
			engine.Err(),
		)
	}

	status := engine.HeartbeatStatus()

	if status.Healthy ||
		status.Misses != HeartbeatMaxMisses ||
		status.Pending {
		t.Fatalf("incorrect failure state: %+v", status)
	}

	if engine.Count() != 0 ||
		engine.Available() != 0 {
		t.Fatal("session resources retained")
	}

	select {
	case <-peerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("peer goroutine did not terminate")
	}

	t.Logf("Missed responses: %d", status.Misses)
	t.Logf("Detection elapsed: %v", time.Since(started))
	t.Log("Unresponsive session automatically closed")
	t.Log("Heartbeat failure cause preserved")
}

func TestAutomaticHeartbeatBlockedWriter(t *testing.T) {
	engine, _ := newHeartbeatRuntimeTestEngine(t)

	// The remote endpoint remains open but never reads.
	started := time.Now()

	select {
	case <-engine.Done():

	case <-time.After(30 * time.Second):
		t.Fatal("blocked writer was not detected")
	}

	if !errors.Is(
		engine.Err(),
		ErrHeartbeatWriteTimeout,
	) {
		t.Fatalf(
			"incorrect failure cause: %v",
			engine.Err(),
		)
	}

	select {
	case <-engine.writer.done:
	case <-time.After(3 * time.Second):
		t.Fatal("writer goroutine did not terminate")
	}

	engine.writer.mu.Lock()
	pending := engine.writer.scheduler.count()
	engine.writer.mu.Unlock()

	if pending != 0 {
		t.Fatal("pending writer frames retained")
	}

	if engine.Available() != 0 {
		t.Fatal("closed engine still accepts streams")
	}

	t.Logf("Detection elapsed: %v", time.Since(started))
	t.Log("Blocked writer automatically terminated")
	t.Log("Pending queue released")
	t.Log("Transmission timeout cause preserved")
}
