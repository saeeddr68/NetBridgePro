package multiplex

import (
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func exchangeEngineHeartbeat(e *Engine) error {
	h := e.router.heartbeat

	ping, err := h.Begin()
	if err != nil {
		return err
	}

	if err := e.writer.Write(ping); err != nil {
		return err
	}

	return h.MarkSent(ping)
}

func waitHeartbeatReceived(
	t *testing.T,
	e *Engine,
	expected uint64,
) {
	t.Helper()

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()

	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		status := e.router.heartbeat.Status()

		if status.Received == expected &&
			!status.Pending &&
			status.Healthy &&
			status.Misses == 0 {
			return
		}

		select {
		case <-e.Done():
			t.Fatalf("engine terminated: %v", e.Err())

		case <-deadline.C:
			t.Fatalf(
				"heartbeat response timeout: %+v",
				status,
			)

		case <-ticker.C:
		}
	}
}

func TestEngineHeartbeatRoundTrip(t *testing.T) {
	_, a, b, _ := enginePair(t)

	if err := exchangeEngineHeartbeat(a); err != nil {
		t.Fatal(err)
	}

	waitHeartbeatReceived(t, a, 1)

	if err := exchangeEngineHeartbeat(b); err != nil {
		t.Fatal(err)
	}

	waitHeartbeatReceived(t, b, 1)

	t.Logf(
		"Initiator RTT: %v",
		a.router.heartbeat.Status().RTT,
	)

	t.Logf(
		"Responder RTT: %v",
		b.router.heartbeat.Status().RTT,
	)

	t.Log("Bidirectional Ping/Pong verified")
}

func TestEngineHeartbeatConcurrent(t *testing.T) {
	_, a, b, _ := enginePair(t)

	const rounds = 32

	for i := 1; i <= rounds; i++ {
		results := make(chan error, 2)

		var wg sync.WaitGroup

		for _, engine := range []*Engine{a, b} {
			wg.Add(1)

			go func(e *Engine) {
				defer wg.Done()
				results <- exchangeEngineHeartbeat(e)
			}(engine)
		}

		wg.Wait()
		close(results)

		for err := range results {
			if err != nil {
				t.Fatal(err)
			}
		}

		waitHeartbeatReceived(t, a, uint64(i))
		waitHeartbeatReceived(t, b, uint64(i))
	}

	for _, engine := range []*Engine{a, b} {
		status := engine.router.heartbeat.Status()

		if status.Sent != rounds ||
			status.Received != rounds ||
			status.Misses != 0 ||
			status.Pending ||
			!status.Healthy {
			t.Fatalf(
				"invalid heartbeat status: %+v",
				status,
			)
		}
	}

	t.Logf("Concurrent heartbeat rounds: %d", rounds)
	t.Logf("Verified Ping/Pong exchanges: %d", rounds*2)
	t.Log("No missed responses")
}

func TestEngineHeartbeatMalformedFrame(t *testing.T) {
	_, a, b, _ := enginePair(t)

	err := a.writer.Write(protocol.Frame{
		Type:     protocol.TypePing,
		StreamID: 0,
		Payload:  []byte{1, 2, 3},
	})

	if err != nil {
		t.Logf("Malformed frame write: %v", err)
	}

	select {
	case <-b.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("malformed heartbeat did not close engine")
	}

	if b.Err() != ErrInvalidHeartbeat {
		t.Fatalf("unexpected engine error: %v", b.Err())
	}

	select {
	case <-a.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("remote engine did not terminate")
	}

	t.Log("Malformed heartbeat rejected")
	t.Log("Both transport endpoints terminated")
}
