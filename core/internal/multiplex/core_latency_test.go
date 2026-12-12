package multiplex

import (
	"bytes"
	"context"
	"io"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoreLatencyBaseline(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 90*time.Second,
	)
	defer cancel()

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(60 * time.Second))
				io.Copy(c, c)
				c.(*net.TCPConn).CloseWrite()
			}(conn)
		}
	}()

	server, client := secureTestEndpoints(
		t, target.Addr().String(),
	)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	attempt, stopAttempt := context.WithTimeout(
		ctx, 10*time.Second,
	)
	defer stopAttempt()

	type result struct {
		engine *SecureEngine
		err    error
	}

	ready := make(chan result, 1)

	go func() {
		raw, err := listener.Accept()
		if err != nil {
			ready <- result{nil, err}
			return
		}

		e, err := EstablishSecureEngine(
			ctx, attempt, server, raw,
			MaxStreamsPerSession, nil,
		)

		ready <- result{e, err}
	}()

	dialer := net.Dialer{}

	raw, err := dialer.DialContext(
		attempt, "tcp", listener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	foreign, err := EstablishSecureEngine(
		ctx, attempt, client, raw,
		MaxStreamsPerSession,
		map[string]string{
			"tcp-main": target.Addr().String(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()

	var iran *SecureEngine

	select {
	case r := <-ready:
		if r.err != nil {
			t.Fatal(r.err)
		}
		iran = r.engine
	case <-attempt.Done():
		t.Fatal(attempt.Err())
	}

	defer iran.Close()
	stopAttempt()

	go func() {
		for {
			accepted, err := foreign.Accept(ctx)
			if err != nil {
				return
			}
			go foreign.Relay(
				accepted.Stream, accepted.Conn,
			)
		}
	}()

	open := func() (
		*net.TCPConn,
		<-chan error,
		time.Duration,
	) {
		t.Helper()

		started := coreClockNow()

		stream, err := iran.Open(ctx, "tcp-main")
		elapsed := coreClockElapsed(started)

		if err != nil {
			t.Fatal(err)
		}

		user, local := relayTCPPair(t)

		user.SetDeadline(
			time.Now().Add(30 * time.Second),
		)

		done := make(chan error, 1)

		go func() {
			defer local.Close()
			done <- iran.Relay(stream, local)
		}()

		return user, done, elapsed
	}

	finish := func(
		user *net.TCPConn,
		done <-chan error,
	) {
		t.Helper()
		defer user.Close()

		if err := user.CloseWrite(); err != nil {
			t.Fatal(err)
		}

		var b [1]byte

		if n, err := user.Read(b[:]); n != 0 || err != io.EOF {
			t.Fatalf("Unexpected close: %d %v", n, err)
		}

		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	exchange := func(
		conn net.Conn,
		payload, received []byte,
	) error {
		if _, err := io.Copy(
			conn, bytes.NewReader(payload),
		); err != nil {
			return err
		}

		if _, err := io.ReadFull(
			conn, received,
		); err != nil {
			return err
		}

		if !bytes.Equal(payload, received) {
			return io.ErrUnexpectedEOF
		}

		return nil
	}

	measure := func(label string, samples int) {
		t.Helper()

		values := make([]time.Duration, 0, samples)
		payload := bytes.Repeat([]byte{0x51}, 512)
		received := make([]byte, len(payload))

		for i := 0; i < samples; i++ {
			user, done, elapsed := open()

			if err := exchange(
				user, payload, received,
			); err != nil {
				user.Close()
				t.Fatal(err)
			}

			finish(user, done)

			values = append(values, elapsed)
		}

		sort.Slice(values, func(i, j int) bool {
			return values[i] < values[j]
		})

		percentile := func(p int) float64 {
			index := (len(values)*p+99)/100 - 1
			return float64(values[index]) /
				float64(time.Microsecond)
		}

		zeros := 0

		for _, v := range values {
			if v == 0 {
				zeros++
			}
		}

		t.Logf(
			"LATENCY %s samples=%d zero=%d p50_us=%.3f p95_us=%.3f p99_us=%.3f max_us=%.3f",
			label, samples, zeros,
			percentile(50), percentile(95),
			percentile(99), percentile(100),
		)
	}

	measure("warmup", 16)
	measure("idle", 256)

	var transferred atomic.Int64
	var workers sync.WaitGroup

	stop := make(chan struct{})
	failures := make(chan error, 4)

	type bulkFlow struct {
		user *net.TCPConn
		done <-chan error
	}

	flows := make([]bulkFlow, 0, 4)

	for i := 0; i < 4; i++ {
		user, done, _ := open()
		flows = append(flows, bulkFlow{user, done})
		defer user.Close()
	}

	for _, flow := range flows {
		workers.Add(1)

		go func(user *net.TCPConn) {
			defer workers.Done()

			payload := bytes.Repeat(
				[]byte{0xA7}, 64*1024,
			)
			received := make([]byte, len(payload))

			for {
				select {
				case <-stop:
					return
				default:
				}

				if err := exchange(
					user, payload, received,
				); err != nil {
					failures <- err
					return
				}

				transferred.Add(int64(len(payload) * 2))
			}
		}(flow.user)
	}

	deadline := time.Now().Add(5 * time.Second)

	for transferred.Load() < 1024*1024 {
		if time.Now().After(deadline) {
			t.Fatal("Bulk traffic did not start")
		}
		time.Sleep(time.Millisecond)
	}

	before := transferred.Load()
	started := time.Now()

	measure("loaded", 256)

	elapsed := time.Since(started)
	total := transferred.Load() - before

	close(stop)
	workers.Wait()

	close(failures)

	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, flow := range flows {
		finish(flow.user, flow.done)
	}

	if total <= 0 {
		t.Fatal("No bulk traffic during measurement")
	}

	t.Logf(
		"BULK bytes=%d seconds=%.6f aggregate_mbps=%.3f",
		total, elapsed.Seconds(),
		float64(total)*8/elapsed.Seconds()/1000000,
	)

	if iran.Count() != 0 || foreign.Count() != 0 {
		t.Fatal("Stream resources retained")
	}

	t.Log("DATA INTEGRITY: PASS")
	t.Log("STREAM CLEANUP: PASS")
}
