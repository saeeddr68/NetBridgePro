package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"netbridgepro/internal/client"
	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/server"
)

func muxRuntimeListener(t *testing.T) *net.TCPListener {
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

	t.Cleanup(func() {
		listener.Close()
	})

	return listener
}

func muxRuntimeConfig(
	t *testing.T,
	dir string,
) (*mvpconfig.Config, string) {
	t.Helper()

	path := filepath.Join(dir, "config.json")

	cfg, err := mvpconfig.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	cfg.Mode = mvpconfig.ModeMux
	cfg.TLS.CAFile = filepath.Join(dir, "ca.crt")
	cfg.TLS.CertFile = filepath.Join(dir, "node.crt")
	cfg.TLS.KeyFile = filepath.Join(dir, "node.key")

	return cfg, path
}

func muxRuntimeSave(
	t *testing.T,
	cfg *mvpconfig.Config,
	path string,
) {
	t.Helper()

	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func muxRuntimeWait(
	t *testing.T,
	ctx context.Context,
	condition func() bool,
) {
	t.Helper()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		if condition() {
			return
		}

		select {
		case <-ctx.Done():
			t.Fatal("MUX runtime condition timed out")
		case <-ticker.C:
		}
	}
}

func muxRuntimeTransfer(
	ctx context.Context,
	address string,
	seed byte,
) error {
	dialer := net.Dialer{
		Timeout: 3 * time.Second,
	}

	conn, err := dialer.DialContext(
		ctx, "tcp", address,
	)

	if err != nil {
		return err
	}

	defer conn.Close()

	if err := conn.SetDeadline(
		time.Now().Add(10 * time.Second),
	); err != nil {
		return err
	}

	payload := make([]byte, 1024*1024)

	for i := range payload {
		payload[i] = byte(i%251) ^ seed
	}

	received := make([]byte, len(payload))
	writeDone := make(chan error, 1)

	go func() {
		_, err := io.Copy(
			conn, bytes.NewReader(payload),
		)
		writeDone <- err
	}()

	_, readErr := io.ReadFull(conn, received)

	if readErr != nil {
		conn.Close()
	}

	writeErr := <-writeDone

	if readErr != nil {
		return readErr
	}

	if writeErr != nil {
		return writeErr
	}

	if !bytes.Equal(payload, received) {
		return fmt.Errorf("payload mismatch")
	}

	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		return err
	}

	var b [1]byte

	if n, err := conn.Read(b[:]); n != 0 || err != io.EOF {
		return fmt.Errorf(
			"half-close failed: n=%d err=%v",
			n, err,
		)
	}

	return nil
}

func TestMuxRuntimeEndToEnd(t *testing.T) {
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
	cc.Remote = tunnelAddr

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

	t.Log("All stream resources released")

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
