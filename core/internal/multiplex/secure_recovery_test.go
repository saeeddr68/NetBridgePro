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

	"netbridgepro/internal/security"
)

type secureRecoveryPair struct {
	id      uint64
	iran    *SecureEngine
	foreign *SecureEngine
}

func TestSecureSupervisorRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	targetAddr := target.Addr().String()

	var echoWG sync.WaitGroup
	echoWG.Add(1)

	go func() {
		defer echoWG.Done()

		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}

			echoWG.Add(1)

			go func(c net.Conn) {
				defer echoWG.Done()
				defer c.Close()

				c.SetDeadline(
					time.Now().Add(10 * time.Second),
				)

				io.Copy(c, c)
			}(conn)
		}
	}()

	defer func() {
		target.Close()
		echoWG.Wait()
	}()

	server, client := secureTestEndpoints(t, targetAddr)

	manager, err := NewSessionManager(4)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	var mu sync.Mutex
	var relayWG sync.WaitGroup

	pairs := make(map[int]secureRecoveryPair)
	all := make([]secureRecoveryPair, 0, 5)

	retryGate := make(chan struct{})

	factory := func(
		lifetime context.Context,
		attempt context.Context,
		slot int,
	) (*Engine, error) {
		mu.Lock()
		previous, replacement := pairs[slot]
		mu.Unlock()

		if replacement {
			select {
			case <-attempt.Done():
				return nil, attempt.Err()
			case <-retryGate:
			}

			select {
			case <-previous.iran.Done():
			case <-attempt.Done():
				return nil, attempt.Err()
			}
		}

		listener, err := net.Listen(
			"tcp", "127.0.0.1:0",
		)
		if err != nil {
			return nil, err
		}
		defer listener.Close()

		stopListener := context.AfterFunc(
			attempt, func() { listener.Close() },
		)
		defer stopListener()

		type result struct {
			engine *SecureEngine
			err    error
		}

		results := make(chan result, 1)

		go func() {
			raw, err := listener.Accept()
			if err != nil {
				results <- result{nil, err}
				return
			}

			engine, err := EstablishSecureEngine(
				lifetime, attempt, server, raw,
				MaxStreamsPerSession, nil,
			)

			results <- result{engine, err}
		}()

		dialer := net.Dialer{}

		raw, err := dialer.DialContext(
			attempt, "tcp",
			listener.Addr().String(),
		)

		if err != nil {
			listener.Close()
			r := <-results
			if r.engine != nil {
				r.engine.Close()
				<-r.engine.Done()
			}
			return nil, err
		}

		foreign, clientErr := EstablishSecureEngine(
			lifetime, attempt, client, raw,
			MaxStreamsPerSession,
			map[string]string{
				"tcp-main": targetAddr,
			},
		)

		r := <-results
		iran := r.engine

		success := false

		defer func() {
			if !success {
				for _, e := range []*SecureEngine{
					iran, foreign,
				} {
					if e != nil {
						e.Close()
						<-e.Done()
					}
				}
			}
		}()

		if clientErr != nil {
			return nil, clientErr
		}

		if r.err != nil {
			return nil, r.err
		}

		if iran == nil || foreign == nil ||
			iran.NodeID() != "node-01" ||
			foreign.NodeID() != "node-01" ||
			iran.SessionID() != foreign.SessionID() {
			return nil, fmt.Errorf(
				"authenticated identity mismatch",
			)
		}

		if err := attempt.Err(); err != nil {
			return nil, err
		}

		id, err := manager.Add(iran.Engine)
		if err != nil {
			return nil, err
		}

		pair := secureRecoveryPair{
			id:      id,
			iran:    iran,
			foreign: foreign,
		}

		mu.Lock()
		pairs[slot] = pair
		all = append(all, pair)
		mu.Unlock()

		relayWG.Add(1)

		go func() {
			defer relayWG.Done()

			acceptCtx, cancelAccept := context.WithCancel(
				lifetime,
			)
			defer cancelAccept()

			go func() {
				select {
				case <-foreign.Done():
					cancelAccept()
				case <-acceptCtx.Done():
				}
			}()

			var streams sync.WaitGroup
			defer streams.Wait()

			for {
				accepted, err := foreign.Accept(acceptCtx)
				if err != nil {
					return
				}

				streams.Add(1)

				go func(a AcceptedStream) {
					defer streams.Done()
					foreign.Relay(a.Stream, a.Conn)
				}(accepted)
			}
		}()

		success = true

		return foreign.Engine, nil
	}

	config := DefaultSupervisorConfig()
	config.InitialDelay = 20 * time.Millisecond
	config.MaximumDelay = 100 * time.Millisecond
	config.DialTimeout = 10 * time.Second
	config.Jitter = false

	supervisor, err := NewReconnectSupervisor(
		ctx, config, factory,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		supervisor.Close()
		manager.Close()
		relayWG.Wait()
	}()

	snapshot := func() (
		map[int]secureRecoveryPair, int,
	) {
		mu.Lock()
		defer mu.Unlock()

		result := make(map[int]secureRecoveryPair)

		for slot, pair := range pairs {
			result[slot] = pair
		}

		return result, len(all)
	}

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 4 &&
			manager.Status().Sessions == 4 &&
			manager.AdmissionAvailable() == 512
	})

	before, created := snapshot()

	if len(before) != 4 || created != 4 {
		t.Fatal("incorrect initial session count")
	}

	ids := make(map[security.SessionID]bool)

	for _, pair := range before {
		id := pair.iran.SessionID()

		if ids[id] {
			t.Fatal("duplicate authenticated session ID")
		}

		ids[id] = true
	}

	t.Log("Four independent authenticated TLS sessions")
	t.Log("Initial admission capacity: 512")

	transfer := func(engine *SecureEngine, seed byte) {
		t.Helper()

		stream, err := engine.Open(ctx, "tcp-main")
		if err != nil {
			t.Fatal(err)
		}

		localListener, err := net.Listen(
			"tcp", "127.0.0.1:0",
		)
		if err != nil {
			t.Fatal(err)
		}
		defer localListener.Close()

		dialer := net.Dialer{}

		user, err := dialer.DialContext(
			ctx, "tcp",
			localListener.Addr().String(),
		)
		if err != nil {
			t.Fatal(err)
		}
		defer user.Close()

		local, err := localListener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer local.Close()

		relayDone := make(chan error, 1)

		go func() {
			relayDone <- engine.Relay(stream, local)
		}()

		user.SetDeadline(
			time.Now().Add(5 * time.Second),
		)

		payload := make([]byte, 1024*1024)

		for i := range payload {
			payload[i] = byte(i%251) ^ seed
		}

		writeDone := make(chan error, 1)

		go func() {
			_, err := io.Copy(
				user, bytes.NewReader(payload),
			)
			writeDone <- err
		}()

		received := make([]byte, len(payload))

		if _, err := io.ReadFull(
			user, received,
		); err != nil {
			t.Fatal(err)
		}

		if err := <-writeDone; err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(payload, received) {
			t.Fatal("secure recovery payload mismatch")
		}

		if err := user.(*net.TCPConn).CloseWrite(); err != nil {
			t.Fatal(err)
		}

		var b [1]byte

		if n, err := user.Read(b[:]); n != 0 || err != io.EOF {
			t.Fatalf("half-close: n=%d err=%v", n, err)
		}

		select {
		case err := <-relayDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("relay shutdown timeout")
		}
	}

	transfer(before[1].iran, 11)
	transfer(before[2].iran, 22)

	waitIntegrationCondition(t, func() bool {
		return manager.AdmissionAvailable() == 512
	})

	t.Log("Encrypted data verified before outage")

	failed := before[2]

	if err := failed.foreign.conn.Close(); err != nil {
		t.Fatal(err)
	}

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 3 &&
			manager.Status().Sessions == 3 &&
			manager.AdmissionAvailable() == 384
	})

	t.Log("One TLS transport interrupted")
	t.Log("Remaining admission capacity: 384")

	for _, slot := range []int{1, 3, 4} {
		transfer(before[slot].iran, byte(slot))
	}

	waitIntegrationCondition(t, func() bool {
		return manager.AdmissionAvailable() == 384
	})

	t.Log("Encrypted data verified on all healthy sessions")

	close(retryGate)

	waitIntegrationCondition(t, func() bool {
		status := supervisor.Status()

		return status.Online == 4 &&
			status.Slots[1].Connections == 2 &&
			manager.Status().Sessions == 4 &&
			manager.AdmissionAvailable() == 512
	})

	after, created := snapshot()

	if created != 5 {
		t.Fatalf("unexpected pair count: %d", created)
	}

	replacement := after[2]

	if replacement.id == failed.id ||
		replacement.iran == failed.iran ||
		replacement.foreign == failed.foreign ||
		ids[replacement.iran.SessionID()] {
		t.Fatal("replacement session identity reused")
	}

	for _, slot := range []int{1, 3, 4} {
		if before[slot] != after[slot] {
			t.Fatalf("healthy slot %d replaced", slot)
		}
	}

	for _, engine := range []*SecureEngine{
		failed.iran, failed.foreign,
	} {
		select {
		case <-engine.Done():
		default:
			t.Fatal("failed engine still running")
		}
	}

	t.Log("Fresh TLS authentication and session ID verified")
	t.Log("Other three TLS sessions preserved")

	transfer(replacement.iran, 99)

	waitIntegrationCondition(t, func() bool {
		return manager.AdmissionAvailable() == 512 &&
			manager.Status().Active == 0
	})

	t.Log("Encrypted data verified after recovery")
	t.Log("Exact bidirectional payload total: 12582912 bytes")
	t.Log("Full admission capacity restored: 512")

	supervisor.Close()
	manager.Close()
	relayWG.Wait()

	mu.Lock()
	completed := append([]secureRecoveryPair(nil), all...)
	mu.Unlock()

	for _, pair := range completed {
		for _, engine := range []*SecureEngine{
			pair.iran, pair.foreign,
		} {
			select {
			case <-engine.Done():
			default:
				t.Fatal("secure engine still running")
			}
		}
	}

	if supervisor.Status().Online != 0 ||
		manager.AdmissionAvailable() != 0 {
		t.Fatal("shutdown retained active capacity")
	}

	t.Log("All ten secure engines terminated")
}
