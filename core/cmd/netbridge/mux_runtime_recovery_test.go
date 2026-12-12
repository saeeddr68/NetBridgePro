package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/client"
	"netbridgepro/internal/server"
)

func TestMuxRuntimeRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	target := muxRuntimeListener(t)
	tunnel := muxRuntimeListener(t)
	public := muxRuntimeListener(t)

	targetPort := target.Addr().(*net.TCPAddr).Port
	tunnelPort := tunnel.Addr().(*net.TCPAddr).Port
	publicPort := public.Addr().(*net.TCPAddr).Port

	tunnelAddr := tunnel.Addr().String()
	publicAddr := public.Addr().String()

	var echoWG sync.WaitGroup

	echoWG.Add(1)

	go func() {
		defer echoWG.Done()

		for {
			conn, err := target.AcceptTCP()

			if err != nil {
				return
			}

			echoWG.Add(1)

			go func(c *net.TCPConn) {
				defer echoWG.Done()
				defer c.Close()

				c.SetDeadline(
					time.Now().Add(15 * time.Second),
				)

				io.Copy(c, c)
			}(conn)
		}
	}()

	defer func() {
		target.Close()
		echoWG.Wait()
	}()

	deployment := filepath.Join(
		t.TempDir(), "deployment",
	)

	if err := generateDeployment(
		net.ParseIP("127.0.0.1"),
		tunnelPort,
		publicPort,
		targetPort,
		deployment,
	); err != nil {
		t.Fatal(err)
	}

	sc, serverPath := muxRuntimeConfig(
		t, filepath.Join(deployment, "iran"),
	)

	cc, clientPath := muxRuntimeConfig(
		t, filepath.Join(deployment, "foreign"),
	)

	sc.Listen = tunnelAddr
	sc.Mappings[0].Listen = publicAddr
	proxy := newMuxFaultProxy(t, tunnelAddr)
	defer proxy.Close()
	cc.Remote = proxy.Address()

	muxRuntimeSave(t, sc, serverPath)
	muxRuntimeSave(t, cc, clientPath)

	for _, path := range []string{
		serverPath, clientPath,
	} {
		var out, errOut bytes.Buffer

		code := runMVP(
			ctx,
			"validate-mvp",
			[]string{"--config", path},
			&out, &errOut,
		)

		if code != 0 ||
			!bytes.Contains(out.Bytes(), []byte("Mode: mux")) {
			t.Fatalf(
				"CLI validation failed: %s %s",
				out.String(), errOut.String(),
			)
		}
	}

	t.Log("Generated deployment and CLI validation passed")

	iran, err := server.NewMux(sc)
	if err != nil {
		t.Fatal(err)
	}

	foreign, err := client.NewMux(cc)
	if err != nil {
		t.Fatal(err)
	}

	tunnel.Close()
	public.Close()

	serverDone := make(chan struct{})
	clientDone := make(chan struct{})

	var serverErr, clientErr error

	go func() {
		defer close(serverDone)
		serverErr = iran.Run(ctx)
	}()

	go func() {
		defer close(clientDone)
		clientErr = foreign.Run(ctx)
	}()

	waitStopped := func() {
		t.Helper()

		for _, done := range []<-chan struct{}{
			serverDone, clientDone,
		} {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("Runtime shutdown timed out")
			}
		}
	}

	defer func() {
		cancel()
		waitStopped()
	}()

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Sessions == 4 &&
			nodes[0].AdmissionAvailable == 512 &&
			foreign.Status().Online == 4
	})

	t.Log("Four authenticated TCP/TLS sessions online")
	t.Log("Initial admission capacity: 512")

	const connections = 16

	results := make(chan error, connections)
	start := make(chan struct{})

	for i := 0; i < connections; i++ {
		go func(seed byte) {
			<-start

			results <- muxRuntimeTransfer(
				ctx, publicAddr, seed,
			)
		}(byte(i))
	}

	close(start)

	var failures []error

	for i := 0; i < connections; i++ {
		if err := <-results; err != nil {
			failures = append(failures, err)
		}
	}

	if len(failures) != 0 {
		t.Fatalf("Transfer failures: %v", failures)
	}

	t.Log("16 concurrent public TCP transfers passed")

	t.Logf(
		"Exact bidirectional payload: %d bytes",
		connections*1024*1024*2,
	)

	t.Log("Payload integrity and TCP half-close verified")

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Active == 0 &&
			nodes[0].Reserved == 0 &&
			nodes[0].AdmissionAvailable == 512
	})

	serverTraffic := iran.TrafficStatus()
	clientTraffic := foreign.TrafficStatus()

	expectedTraffic := uint64(connections * 1024 * 1024)

	if serverTraffic.SentBytes != expectedTraffic ||
		serverTraffic.ReceivedBytes != expectedTraffic ||
		clientTraffic.SentBytes != expectedTraffic ||
		clientTraffic.ReceivedBytes != expectedTraffic {
		t.Fatalf(
			"traffic mismatch: server=%+v client=%+v expected=%d",
			serverTraffic, clientTraffic, expectedTraffic,
		)
	}

	t.Log("Exact runtime traffic counters verified")
	t.Log("All stream resources released")

	// Capture the original physical connections.
	muxRuntimeWait(t, ctx, func() bool {
		return proxy.Count() == 4
	})

	original := make(map[uint64]bool)

	for _, id := range proxy.IDs() {
		original[id] = true
	}

	proxy.SetBlocked(true)

	removed, ok := proxy.CutOne()

	if !ok {
		t.Fatal("Failed to cut physical session")
	}

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Sessions == 3 &&
			nodes[0].AdmissionAvailable == 384 &&
			foreign.Status().Online == 3 &&
			proxy.Count() == 3
	})

	t.Log("Single physical session failure detected")
	t.Log("Three sessions remain online; capacity 384")

	for _, id := range proxy.IDs() {
		if id == removed || !original[id] {
			t.Fatal("Unexpected surviving physical link")
		}
	}

	for i := 0; i < 8; i++ {
		if err := muxRuntimeTransfer(
			ctx, publicAddr, byte(i+32),
		); err != nil {
			t.Fatalf("Transfer during outage: %v", err)
		}
	}

	t.Log("Eight transfers passed during partial outage")

	proxy.SetBlocked(false)

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Sessions == 4 &&
			nodes[0].AdmissionAvailable == 512 &&
			foreign.Status().Online == 4 &&
			proxy.Count() == 4
	})

	fresh := 0

	for _, id := range proxy.IDs() {
		if id == removed {
			t.Fatal("Removed connection unexpectedly reused")
		}

		if !original[id] {
			fresh++
		}
	}

	if fresh != 1 {
		t.Fatalf("Expected one fresh link, got %d", fresh)
	}

	t.Log("Failed session recovered automatically")
	t.Log("Three original physical sessions preserved")

	for i := 0; i < 8; i++ {
		if err := muxRuntimeTransfer(
			ctx, publicAddr, byte(i+64),
		); err != nil {
			t.Fatalf("Transfer after recovery: %v", err)
		}
	}

	t.Log("Eight transfers passed after recovery")

	// Simulate complete physical transport failure.
	proxy.SetBlocked(true)
	proxy.CutAll()

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Sessions == 0 &&
			foreign.Status().Online == 0 &&
			proxy.Count() == 0
	})

	t.Log("Complete transport outage detected")

	unavailable, err := net.DialTimeout(
		"tcp", publicAddr, time.Second,
	)

	if err != nil {
		t.Fatal(err)
	}

	unavailable.SetReadDeadline(
		time.Now().Add(3 * time.Second),
	)

	var unavailableData [1]byte

	n, readErr := unavailable.Read(unavailableData[:])
	unavailable.Close()

	if n != 0 || readErr == nil {
		t.Fatal("Public connection accepted without sessions")
	}

	if e, ok := readErr.(net.Error); ok && e.Timeout() {
		t.Fatal("Unavailable public connection not closed")
	}

	t.Log("Public admission rejected during total outage")

	proxy.SetBlocked(false)

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Sessions == 4 &&
			nodes[0].AdmissionAvailable == 512 &&
			foreign.Status().Online == 4 &&
			proxy.Count() == 4
	})

	t.Log("All four sessions recovered without runtime restart")

	for i := 0; i < 8; i++ {
		if err := muxRuntimeTransfer(
			ctx, publicAddr, byte(i+96),
		); err != nil {
			t.Fatalf("Transfer after total recovery: %v", err)
		}
	}

	muxRuntimeWait(t, ctx, func() bool {
		nodes := iran.Snapshot()

		return len(nodes) == 1 &&
			nodes[0].Manager.Active == 0 &&
			nodes[0].Reserved == 0 &&
			nodes[0].AdmissionAvailable == 512
	})

	finalServerTraffic := iran.TrafficStatus()
	finalClientTraffic := foreign.TrafficStatus()

	expectedFinal := uint64((connections + 24) * 1024 * 1024)

	if finalServerTraffic.SentBytes != expectedFinal ||
		finalServerTraffic.ReceivedBytes != expectedFinal ||
		finalClientTraffic.SentBytes != expectedFinal ||
		finalClientTraffic.ReceivedBytes != expectedFinal {
		t.Fatalf(
			"traffic counters after recovery: server=%+v client=%+v expected=%d",
			finalServerTraffic, finalClientTraffic, expectedFinal,
		)
	}

	t.Log("Traffic counters preserved across reconnects")
	t.Log("Full recovery payload integrity verified")
	t.Log("All stream capacity restored")

	cancel()

	select {
	case <-serverDone:
		if serverErr != nil {
			t.Fatal(serverErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Server shutdown timed out")
	}

	select {
	case <-clientDone:
		if clientErr != nil {
			t.Fatal(clientErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Client shutdown timed out")
	}

	nodes := iran.Snapshot()

	if len(nodes) != 1 ||
		!nodes[0].Manager.Closed ||
		nodes[0].Manager.Sessions != 0 ||
		foreign.Status().Online != 0 {
		t.Fatal("Runtime retained active sessions")
	}

	t.Log("Both runtimes terminated cleanly")

	for _, address := range []string{
		tunnelAddr, publicAddr,
	} {
		listener, err := net.Listen("tcp", address)

		if err != nil {
			t.Fatalf(
				"Listener not released: %s: %v",
				address, err,
			)
		}

		listener.Close()
	}

	t.Log("Tunnel and public listener ports released")

	for _, item := range []struct {
		role string
		path string
	}{
		{"server", serverPath},
		{"client", clientPath},
	} {
		stopped, stop := context.WithCancel(
			context.Background(),
		)
		stop()

		var out, errOut bytes.Buffer

		code := runMVP(
			stopped,
			item.role,
			[]string{"--config", item.path},
			&out, &errOut,
		)

		expected := "Starting MUX " + item.role

		if code != 0 ||
			!bytes.Contains(
				out.Bytes(), []byte(expected),
			) {
			t.Fatalf(
				"CLI routing failed: %s %s",
				out.String(), errOut.String(),
			)
		}
	}

	t.Log("CLI selected both MUX runtime implementations")
}
