package multiplex

import (
	"bytes"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestConcurrentFrameWriter(t *testing.T) {
	const streams = 128
	const framesPerStream = 32

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	deadline := time.Now().Add(20 * time.Second)
	right.SetDeadline(deadline)

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	var wg sync.WaitGroup

	errors := make(chan error, streams)

	for i := 1; i <= streams; i++ {
		wg.Add(1)

		go func(id uint32) {
			defer wg.Done()

			for seq := 0; seq < framesPerStream; seq++ {
				payload := []byte(fmt.Sprintf(
					"stream=%d;sequence=%d", id, seq,
				))

				err := writer.Write(protocol.Frame{
					Type:     protocol.TypeData,
					StreamID: id,
					Payload:  payload,
				})

				if err != nil {
					errors <- err
					return
				}
			}
		}(uint32(i))
	}

	received := make(map[uint32]int)

	for i := 0; i < streams*framesPerStream; i++ {
		frame, err := protocol.ReadFrame(right)
		if err != nil {
			t.Fatal(err)
		}

		if frame.Type != protocol.TypeData ||
			frame.StreamID == 0 ||
			frame.StreamID > streams {
			t.Fatal("invalid frame")
		}

		seq := received[frame.StreamID]

		expected := []byte(fmt.Sprintf(
			"stream=%d;sequence=%d",
			frame.StreamID, seq,
		))

		if !bytes.Equal(frame.Payload, expected) {
			t.Fatal("frame corruption or ordering error")
		}

		received[frame.StreamID]++
	}

	wg.Wait()
	close(errors)

	for err := range errors {
		t.Fatal(err)
	}

	for id := uint32(1); id <= streams; id++ {
		if received[id] != framesPerStream {
			t.Fatalf("incomplete stream %d", id)
		}
	}

	t.Logf("Verified %d streams and %d frames",
		streams, streams*framesPerStream)
}

func TestWriterClosed(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	writer.Close()

	err = writer.Write(protocol.Frame{
		Type: protocol.TypePing,
	})

	if err != ErrWriterClosed {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWriterInvalidFrame(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	err = writer.Write(protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 0,
	})

	if err == nil {
		t.Fatal("invalid frame accepted")
	}
}
