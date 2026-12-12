package multiplex

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestEngineCleanupInvalidTargets(t *testing.T) {
	cases := []struct {
		name    string
		targets map[string]string
	}{
		{"empty", nil},
		{"invalid-name", map[string]string{
			"": "127.0.0.1:9090",
		}},
		{"non-loopback", map[string]string{
			"tcp-main": "192.0.2.1:9090",
		}},
		{"invalid-port", map[string]string{
			"tcp-main": "127.0.0.1:65536",
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			left, right := net.Pipe()
			defer left.Close()
			defer right.Close()

			engine, err := NewEngine(
				context.Background(),
				left,
				MaxStreamsPerSession,
				false,
				tc.targets,
			)

			if engine != nil || err == nil {
				if engine != nil {
					engine.Close()
				}
				t.Fatal("invalid targets accepted")
			}

			if err := right.SetReadDeadline(
				time.Now().Add(time.Second),
			); err != nil && err != io.ErrClosedPipe {
				t.Fatal(err)
			}

			var data [1]byte

			n, err := right.Read(data[:])

			if n != 0 || err != io.EOF {
				t.Fatalf(
					"expected closed transport: n=%d err=%v",
					n, err,
				)
			}
		})
	}
}

func TestEngineCleanupEarlyOwnership(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	engine, err := NewEngine(
		context.Background(),
		left,
		MaxStreamsPerSession,
		true,
		map[string]string{
			"tcp-main": "127.0.0.1:9090",
		},
	)

	if engine != nil || err == nil {
		if engine != nil {
			engine.Close()
		}
		t.Fatal("invalid initiator accepted")
	}

	left.SetWriteDeadline(time.Now().Add(time.Second))
	right.SetReadDeadline(time.Now().Add(time.Second))

	result := make(chan error, 1)

	go func() {
		_, err := left.Write([]byte{42})
		result <- err
	}()

	var data [1]byte

	if _, err := io.ReadFull(right, data[:]); err != nil {
		t.Fatal(err)
	}

	if err := <-result; err != nil {
		t.Fatal(err)
	}

	if data[0] != 42 {
		t.Fatal("caller-owned transport corrupted")
	}
}

func TestEngineCleanupWriterTermination(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	engine, err := NewEngine(
		context.Background(),
		left,
		MaxStreamsPerSession,
		true,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer engine.Close()

	engine.Close()

	select {
	case <-engine.writer.done:
	case <-time.After(time.Second):
		t.Fatal("writer did not terminate")
	}

	select {
	case <-engine.Done():
	case <-time.After(time.Second):
		t.Fatal("engine did not terminate")
	}
}
