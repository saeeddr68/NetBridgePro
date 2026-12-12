package multiplex

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func TestOpenerConcurrentOrdering(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	stop := context.AfterFunc(ctx, func() {
		left.Close()
		right.Close()
	})
	defer stop()

	session, err := NewSession(ctx, 128, true)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	opener, err := NewOpener(session, writer)
	if err != nil {
		t.Fatal(err)
	}

	const count = 64

	peerResult := make(chan error, 1)

	go func() {
		for id := uint32(1); id <= count; id++ {
			f, err := protocol.ReadFrame(right)
			if err != nil {
				peerResult <- err
				return
			}

			mapping, err := ParseOpenRequest(f)

			if err != nil || f.StreamID != id ||
				mapping != "tcp-main" {
				peerResult <- errors.New(
					"incorrect open ordering",
				)
				return
			}

			ack, _ := OpenAcknowledgement(id)

			if err := protocol.WriteFrame(
				right, ack,
			); err != nil {
				peerResult <- err
				return
			}
		}

		peerResult <- nil
	}()

	go ReadFrames(ctx, left, func(
		f protocol.Frame,
	) error {
		handled, err := opener.Handle(f)
		if err != nil {
			return err
		}
		if !handled {
			return ErrInvalidMuxFrame
		}
		return nil
	})

	var wg sync.WaitGroup
	results := make(chan error, count)

	for i := 0; i < count; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			stream, err := opener.Open(
				ctx, "tcp-main",
			)

			if err == nil &&
				stream.State() != StreamOpen {
				err = ErrStreamState
			}

			results <- err
		}()
	}

	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}

	if err := <-peerResult; err != nil {
		t.Fatal(err)
	}

	if session.Count() != count {
		t.Fatal("incorrect stream count")
	}

	t.Log("64 concurrent Open requests verified")
}

func TestOpenerRejection(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	stop := context.AfterFunc(ctx, func() {
		left.Close()
		right.Close()
	})
	defer stop()

	session, err := NewSession(ctx, 128, true)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	writer, err := NewFrameWriter(left)
	if err != nil {
		t.Fatal(err)
	}

	opener, err := NewOpener(session, writer)
	if err != nil {
		t.Fatal(err)
	}

	peerResult := make(chan error, 1)

	go func() {
		frame, err := protocol.ReadFrame(right)
		if err != nil {
			peerResult <- err
			return
		}

		reset, _ := ResetFrame(frame.StreamID)
		peerResult <- protocol.WriteFrame(right, reset)
	}()

	go ReadFrames(ctx, left, func(
		f protocol.Frame,
	) error {
		_, err := opener.Handle(f)
		return err
	})

	_, err = opener.Open(ctx, "tcp-main")

	if !errors.Is(err, ErrOpenRejected) {
		t.Fatalf("unexpected error: %v", err)
	}

	if err := <-peerResult; err != nil {
		t.Fatal(err)
	}

	if session.Count() != 0 {
		t.Fatal("rejected stream retained")
	}

	if session.Available() != 128 {
		t.Fatal("stream capacity not restored")
	}
}
