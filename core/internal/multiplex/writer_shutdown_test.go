package multiplex

import (
	"net"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func testWriterUnderPressure(
	t *testing.T,
	remoteFailure bool,
) {
	t.Helper()

	const requests = 512

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	results := make(chan error, requests)
	start := make(chan struct{})

	var wg sync.WaitGroup

	for i := 0; i < requests; i++ {
		wg.Add(1)

		go func(index int) {
			defer wg.Done()

			<-start

			results <- writer.Write(protocol.Frame{
				Type: protocol.TypeData,
				StreamID: uint32(
					index%MaxStreamsPerSession + 1,
				),
				Payload: make([]byte, MaxDataFrameSize),
			})
		}(i)
	}

	close(start)

	deadline := time.Now().Add(5 * time.Second)

	for {
		writer.mu.Lock()
		queued := writer.scheduler.count()
		writer.mu.Unlock()

		if queued == MaxQueuedFrames {
			t.Logf("Queue saturated: %d frames", queued)
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf(
				"queue did not saturate: %d", queued,
			)
		}

		time.Sleep(time.Millisecond)
	}

	select {
	case err := <-results:
		t.Fatalf("request completed prematurely: %v", err)
	default:
	}

	started := time.Now()

	if remoteFailure {
		right.Close()
	} else {
		go writer.Close()
	}

	completed := make(chan struct{})

	go func() {
		wg.Wait()
		close(completed)
	}()

	select {
	case <-completed:
	case <-time.After(3 * time.Second):
		t.Fatal("pending writers failed to terminate")
	}

	select {
	case <-writer.done:
	case <-time.After(3 * time.Second):
		t.Fatal("writer goroutine failed to terminate")
	}

	close(results)

	failed := 0

	for err := range results {
		if err == nil {
			t.Error("unexpected successful write")
		} else {
			failed++
		}
	}

	if failed != requests {
		t.Fatalf(
			"incorrect failure count: %d", failed,
		)
	}

	writer.mu.Lock()
	remaining := writer.scheduler.count()
	closed := writer.closed
	writer.mu.Unlock()

	if remaining != 0 || !closed {
		t.Fatal("writer resources retained")
	}

	err = writer.Write(protocol.Frame{
		Type: protocol.TypePing,
	})

	if err != ErrWriterClosed {
		t.Fatalf("unexpected closed writer result: %v", err)
	}

	t.Logf("Released requests: %d/%d", failed, requests)
	t.Logf("Shutdown elapsed: %v", time.Since(started))
	t.Log("Pending queue empty")
	t.Log("Writer goroutine terminated")
}

func TestWriterShutdownUnderPressure(t *testing.T) {
	testWriterUnderPressure(t, false)
}

func TestWriterRemoteFailureUnderPressure(t *testing.T) {
	testWriterUnderPressure(t, true)
}
