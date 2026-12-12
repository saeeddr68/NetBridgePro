package multiplex

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestEngineConcurrent128(t *testing.T) {
	const streams = 128
	const payloadSize = 512 * 1024

	ctx, cancel := context.WithTimeout(
		context.Background(), 60*time.Second,
	)
	defer cancel()

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	a, err := NewEngine(
		ctx, left, streams, true, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	b, err := NewEngine(
		ctx, right, streams, false,
		map[string]string{
			"tcp-main": listener.Addr().String(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	results := make(chan error, streams*4)
	start := make(chan struct{})
	var wg sync.WaitGroup

	run := func(fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- fn()
		}()
	}

	for i := 0; i < streams; i++ {
		run(func() error {
			conn, err := listener.Accept()
			if err != nil {
				return err
			}
			defer conn.Close()

			conn.SetDeadline(
				time.Now().Add(45 * time.Second),
			)

			_, err = io.Copy(conn, conn)
			if err != nil {
				return err
			}

			return conn.(*net.TCPConn).CloseWrite()
		})

		run(func() error {
			accepted, err := b.Accept(ctx)
			if err != nil {
				return err
			}

			return b.Relay(
				accepted.Stream, accepted.Conn,
			)
		})
	}

	type flow struct {
		stream *Stream
		user   *net.TCPConn
		local  *net.TCPConn
	}

	flows := make([]flow, streams)

	for i := range flows {
		stream, err := a.Open(ctx, "tcp-main")
		if err != nil {
			t.Fatal(err)
		}

		user, local := relayTCPPair(t)
		defer user.Close()
		defer local.Close()

		user.SetDeadline(
			time.Now().Add(45 * time.Second),
		)

		flows[i] = flow{stream, user, local}
	}

	if a.Count() != streams ||
		b.Count() != streams {
		t.Fatal("128 simultaneous streams not established")
	}

	if a.Available() != 0 ||
		b.Available() != 0 {
		t.Fatal("incorrect capacity accounting")
	}

	t.Log("128 simultaneous streams established")

	for i, f := range flows {
		i, f := i, f

		run(func() error {
			<-start
			return a.Relay(f.stream, f.local)
		})

		run(func() error {
			<-start

			payload := make([]byte, payloadSize)

			for j := range payload {
				payload[j] = byte((i*31 + j) % 251)
			}

			sent := make(chan error, 1)

			go func() {
				_, err := io.Copy(
					f.user,
					bytes.NewReader(payload),
				)
				if err == nil {
					err = f.user.CloseWrite()
				}
				sent <- err
			}()

			received, err := io.ReadAll(f.user)
			if err != nil {
				f.user.Close()
				<-sent
				return err
			}

			if err := <-sent; err != nil {
				return err
			}

			if !bytes.Equal(received, payload) {
				return fmt.Errorf(
					"stream %d mismatch: got=%d want=%d",
					i, len(received), len(payload),
				)
			}

			return nil
		})
	}

	started := time.Now()
	close(start)

	go func() {
		wg.Wait()
		close(results)
	}()

	for err := range results {
		if err != nil {
			t.Error(err)
			cancel()
			listener.Close()
		}
	}

	if t.Failed() {
		return
	}

	elapsed := time.Since(started)

	if a.Count() != 0 || b.Count() != 0 {
		t.Fatal("stream resources retained")
	}

	if a.Available() != streams ||
		b.Available() != streams {
		t.Fatal("capacity not restored")
	}

	total := int64(streams) *
		int64(payloadSize) * 2

	mbps := float64(total) * 8 /
		elapsed.Seconds() / 1000000

	t.Logf("Streams verified: %d", streams)
	t.Logf("Total bytes: %d", total)
	t.Logf("Elapsed: %v", elapsed)
	t.Logf("Local aggregate throughput: %.2f Mbps", mbps)
	t.Log("All stream resources released")
}
