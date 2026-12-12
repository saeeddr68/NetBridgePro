package multiplex

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func newDataIntegration(
	t *testing.T,
) (*ReconnectSupervisor, *supervisorIntegrationFixture) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		listener.Close()
	})

	go func() {
		for {
			conn, err := listener.Accept()

			if err != nil {
				return
			}

			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(20 * time.Second))
				io.Copy(c, c)
			}(conn)
		}
	}()

	manager, err := NewSessionManager(4)

	if err != nil {
		t.Fatal(err)
	}

	f := &supervisorIntegrationFixture{
		manager:   manager,
		target:    listener.Addr().String(),
		pairs:     make(map[int]integrationEnginePair),
		retryGate: make(chan struct{}),
	}

	config := DefaultSupervisorConfig()

	config.InitialDelay = 20 * time.Millisecond
	config.MaximumDelay = 100 * time.Millisecond
	config.DialTimeout = 10 * time.Second
	config.Jitter = false

	factory := func(
		lifetime context.Context,
		attempt context.Context,
		slot int,
	) (*Engine, error) {
		engine, err := f.create(
			lifetime, attempt, slot,
		)

		if err != nil {
			return nil, err
		}

		go func() {
			for {
				accepted, err := engine.Accept(lifetime)

				if err != nil {
					return
				}

				go engine.Relay(
					accepted.Stream,
					accepted.Conn,
				)
			}
		}()

		return engine, nil
	}

	supervisor, err := NewReconnectSupervisor(
		context.Background(),
		config,
		factory,
	)

	if err != nil {
		manager.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		supervisor.Close()
		manager.Close()
	})

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 4 &&
			manager.Status().Sessions == 4 &&
			manager.AdmissionAvailable() == 512
	})

	return supervisor, f
}

func dataIntegrationTCPPair(
	t *testing.T,
) (*net.TCPConn, *net.TCPConn) {
	t.Helper()

	listener, err := net.ListenTCP(
		"tcp",
		&net.TCPAddr{
			IP: net.ParseIP("127.0.0.1"),
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()

	client, err := net.DialTCP(
		"tcp",
		nil,
		listener.Addr().(*net.TCPAddr),
	)

	if err != nil {
		t.Fatal(err)
	}

	server, err := listener.AcceptTCP()

	if err != nil {
		client.Close()
		t.Fatal(err)
	}

	t.Cleanup(func() {
		client.Close()
		server.Close()
	})

	client.SetDeadline(
		time.Now().Add(10 * time.Second),
	)

	return client, server
}

func openDataIntegrationStream(
	t *testing.T,
	engine *Engine,
) (*Stream, *net.TCPConn, <-chan error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)

	defer cancel()

	stream, err := engine.Open(ctx, "tcp-main")

	if err != nil {
		t.Fatal(err)
	}

	client, local := dataIntegrationTCPPair(t)

	done := make(chan error, 1)

	go func() {
		done <- engine.Relay(stream, local)
	}()

	return stream, client, done
}

func verifyIntegrationEcho(
	t *testing.T,
	conn net.Conn,
	seed byte,
) {
	t.Helper()

	payload := make([]byte, 1024*1024)

	for i := range payload {
		payload[i] = byte(i%251) ^ seed
	}

	received := make([]byte, len(payload))
	writeDone := make(chan error, 1)

	conn.SetDeadline(
		time.Now().Add(5 * time.Second),
	)

	go func() {
		_, err := io.Copy(
			conn,
			bytes.NewReader(payload),
		)

		writeDone <- err
	}()

	_, readErr := io.ReadFull(conn, received)

	if readErr != nil {
		conn.Close()
	}

	writeErr := <-writeDone

	if writeErr != nil {
		t.Fatalf("payload write failed: %v", writeErr)
	}

	if readErr != nil {
		t.Fatalf("payload read failed: %v", readErr)
	}

	if !bytes.Equal(payload, received) {
		t.Fatal("payload integrity mismatch")
	}
}

func finishIntegrationStream(
	t *testing.T,
	conn *net.TCPConn,
	done <-chan error,
) {
	t.Helper()

	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}

	conn.SetReadDeadline(
		time.Now().Add(5 * time.Second),
	)

	var tail [1]byte

	n, err := conn.Read(tail[:])

	if n != 0 || err != io.EOF {
		t.Fatalf(
			"expected clean EOF: n=%d err=%v",
			n, err,
		)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("relay failed: %v", err)
		}

	case <-time.After(5 * time.Second):
		t.Fatal("relay shutdown timed out")
	}
}

func TestSupervisorDataDuringRecovery(t *testing.T) {
	supervisor, f := newDataIntegration(t)

	before, _ := f.snapshot()

	healthy := before[1]
	failed := before[2]

	_, healthyConn, healthyDone :=
		openDataIntegrationStream(t, healthy.iran)

	failedStream, failedConn, failedDone :=
		openDataIntegrationStream(t, failed.iran)

	verifyIntegrationEcho(t, healthyConn, 11)
	verifyIntegrationEcho(t, failedConn, 22)

	t.Log("Both initial streams transferred exact payloads")

	if err := failed.foreign.conn.Close(); err != nil {
		t.Fatal(err)
	}

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 3 &&
			f.manager.Status().Sessions == 3
	})

	select {
	case <-failedStream.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("failed stream not terminated")
	}

	select {
	case <-failedDone:
	case <-time.After(5 * time.Second):
		t.Fatal("failed relay not terminated")
	}

	t.Log("Interrupted stream terminated")

	verifyIntegrationEcho(t, healthyConn, 33)

	t.Log("Existing healthy stream survived interruption")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)

	managed, err := f.manager.Open(ctx, "tcp-main")
	cancel()

	if err != nil {
		t.Fatal(err)
	}

	defer managed.Close()

	if managed.SessionID() == failed.id {
		t.Fatal("manager selected failed session")
	}

	client, local := dataIntegrationTCPPair(t)

	managedDone := make(chan error, 1)

	go func() {
		managedDone <- managed.Relay(local)
	}()

	verifyIntegrationEcho(t, client, 44)

	finishIntegrationStream(
		t, client, managedDone,
	)

	t.Log("New managed stream transferred during outage")

	f.allowRecovery()

	waitIntegrationCondition(t, func() bool {
		return supervisor.Status().Online == 4 &&
			supervisor.Status().Slots[1].Connections == 2 &&
			f.manager.Status().Sessions == 4
	})

	after, created := f.snapshot()

	replacement := after[2]

	if created != 5 || replacement.id == failed.id {
		t.Fatal("replacement session mismatch")
	}

	_, replacementConn, replacementDone :=
		openDataIntegrationStream(
			t, replacement.iran,
		)

	verifyIntegrationEcho(t, replacementConn, 55)

	t.Log("Replacement session transferred exact payload")

	verifyIntegrationEcho(t, healthyConn, 66)

	finishIntegrationStream(
		t, replacementConn, replacementDone,
	)

	finishIntegrationStream(
		t, healthyConn, healthyDone,
	)

	waitIntegrationCondition(t, func() bool {
		return f.manager.AdmissionAvailable() == 512 &&
			f.manager.Reserved() == 0
	})

	t.Log("Healthy stream survived complete recovery cycle")
	t.Log("Six exact 1 MiB echo transfers verified")
	t.Log("Total application payload: 12 MiB bidirectional")
	t.Log("All 512 admission slots restored")
}
