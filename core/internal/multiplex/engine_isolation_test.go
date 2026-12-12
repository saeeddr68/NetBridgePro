package multiplex

import (
	"bytes"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

func TestEngineSlowStreamIsolation(t *testing.T) {
	const fastStreams = 16
	const fastSize = 512 * 1024

	ctx, a, b, listener := enginePair(t)

	openPair := func() (*Stream, AcceptedStream) {
		t.Helper()

		stream, err := a.Open(ctx, "tcp-main")
		if err != nil {
			t.Fatal(err)
		}

		accepted, err := b.Accept(ctx)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			accepted.Conn.Close()
		})

		listener.(*net.TCPListener).SetDeadline(
			time.Now().Add(2 * time.Second),
		)

		target, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			target.Close()
		})

		return stream, accepted
	}

	slow, remoteSlow := openPair()

	slowPayload := bytes.Repeat(
		[]byte{0x5A},
		InitialStreamWindow*4,
	)

	slowSent := make(chan error, 1)

	go func() {
		slowSent <- slow.SendData(
			a.writer, slowPayload,
		)
	}()

	deadline := time.Now().Add(3 * time.Second)

	for slow.sendWindow.Available() != 0 ||
		remoteSlow.Stream.recvWindow.Available() != 0 {

		if time.Now().After(deadline) {
			t.Fatal("slow stream did not exhaust its window")
		}

		select {
		case err := <-slowSent:
			t.Fatalf("slow stream finished early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}

	t.Log("Slow stream window exhausted: 256 KiB")

	type pair struct {
		local  *Stream
		remote *Stream
	}

	pairs := make([]pair, fastStreams)

	for i := range pairs {
		local, remote := openPair()
		pairs[i] = pair{local, remote.Stream}
	}

	results := make(chan error, fastStreams)
	var wg sync.WaitGroup

	started := time.Now()

	for i, p := range pairs {
		i, p := i, p

		wg.Add(1)

		go func() {
			defer wg.Done()

			payload := bytes.Repeat(
				[]byte{byte(i + 1)},
				fastSize,
			)

			sent := make(chan error, 1)

			go func() {
				sent <- p.local.SendData(
					a.writer, payload,
				)
			}()

			received := make([]byte, 0, fastSize)
			buf := make([]byte, MaxDataFrameSize)

			for len(received) < fastSize {
				n, err := p.remote.buffer.Read(
					ctx, buf,
				)

				if err != nil {
					results <- err
					return
				}

				received = append(
					received, buf[:n]...,
				)

				frame, err := p.remote.ReturnCredit(
					uint32(n),
				)
				if err != nil {
					results <- err
					return
				}

				if err := b.writer.Write(frame); err != nil {
					results <- err
					return
				}
			}

			if err := <-sent; err != nil {
				results <- err
				return
			}

			if !bytes.Equal(received, payload) {
				results <- fmt.Errorf(
					"fast stream %d data mismatch", i,
				)
				return
			}

			results <- nil
		}()
	}

	completed := make(chan struct{})

	go func() {
		wg.Wait()
		close(completed)
	}()

	select {
	case <-completed:
	case <-time.After(5 * time.Second):
		a.Close()
		b.Close()
		t.Fatal("fast streams blocked by slow stream")
	}

	for i := 0; i < fastStreams; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}

	elapsed := time.Since(started)

	select {
	case err := <-slowSent:
		t.Fatalf("slow stream unexpectedly finished: %v", err)
	default:
	}

	if slow.sendWindow.Available() != 0 {
		t.Fatal("slow stream received unexpected credit")
	}

	t.Logf("Fast streams verified: %d", fastStreams)
	t.Logf("Fast bytes verified: %d", fastStreams*fastSize)
	t.Logf("Fast transfer elapsed: %v", elapsed)
	t.Log("Slow stream remained blocked")

	received := make([]byte, 0, len(slowPayload))
	buf := make([]byte, MaxDataFrameSize)

	for len(received) < len(slowPayload) {
		n, err := remoteSlow.Stream.buffer.Read(
			ctx, buf,
		)

		if err != nil {
			t.Fatal(err)
		}

		received = append(received, buf[:n]...)

		frame, err := remoteSlow.Stream.ReturnCredit(
			uint32(n),
		)
		if err != nil {
			t.Fatal(err)
		}

		if err := b.writer.Write(frame); err != nil {
			t.Fatal(err)
		}
	}

	select {
	case err := <-slowSent:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if !bytes.Equal(received, slowPayload) {
		t.Fatal("slow stream recovery data mismatch")
	}

	t.Logf("Slow stream recovered: %d bytes", len(received))

	a.Close()
	b.Close()

	waitEngineDone(t, a)
	waitEngineDone(t, b)

	if a.Count() != 0 || b.Count() != 0 {
		t.Fatal("stream resources retained")
	}

	t.Log("All stream resources released")
}
