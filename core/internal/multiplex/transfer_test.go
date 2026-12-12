package multiplex

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestTransferBeyondWindow(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	a, err := NewStream(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Dispose()

	b, err := NewStream(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Dispose()

	if err := a.Activate(); err != nil {
		t.Fatal(err)
	}

	if err := b.Activate(); err != nil {
		t.Fatal(err)
	}

	wa, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}
	defer wa.Close()

	wb, err := NewFrameWriter(right)
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()

	go ReadFrames(ctx, left, a.Dispatch)
	go ReadFrames(ctx, right, b.Dispatch)

	payload := make([]byte, 2*1024*1024)

	for i := range payload {
		payload[i] = byte(i % 251)
	}

	var received bytes.Buffer
	result := make(chan error, 1)

	go func() {
		result <- b.DrainTo(wb, &received)
	}()

	if err := a.SendData(wa, payload); err != nil {
		t.Fatal(err)
	}

	if err := a.CloseLocal(); err != nil {
		t.Fatal(err)
	}

	if err := wa.Write(protocol.Frame{
		Type:     protocol.TypeClose,
		StreamID: 1,
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("transfer timeout")
	}

	if !bytes.Equal(payload, received.Bytes()) {
		t.Fatal("transferred data mismatch")
	}

	t.Logf("Verified %d bytes across flow windows",
		len(payload))
}

func TestTransferInvalidParameters(t *testing.T) {
	s, err := NewStream(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Dispose()

	if err := s.SendData(nil, []byte("x")); err == nil {
		t.Fatal("nil writer accepted")
	}

	if err := s.DrainTo(nil, nil); err == nil {
		t.Fatal("invalid destination accepted")
	}
}
