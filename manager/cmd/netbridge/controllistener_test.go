package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"testing"
	"time"
)

func TestControlListenerUnsafeTLS(t *testing.T) {
	if controlListenerValidate(nil) == nil {
		t.Fatal("nil TLS accepted")
	}

	if controlListenerValidate(
		&tls.Config{},
	) == nil {
		t.Fatal("unsafe TLS accepted")
	}

	serverCert, _, roots, _, clientPin :=
		controlTransportTestPKI(t)

	cfg, err := controlTransportTLS(
		serverCert, roots, clientPin, true, "",
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := controlListenerValidate(cfg); err != nil {
		t.Fatal(err)
	}

	cfg.VerifyConnection = nil

	if controlListenerValidate(cfg) == nil {
		t.Fatal("missing certificate pinning accepted")
	}
}

func TestControlListenerTCPReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	serverCert, clientCert, roots, serverPin, clientPin :=
		controlTransportTestPKI(t)

	serverTLS, err := controlTransportTLS(
		serverCert, roots, clientPin, true, "",
	)
	if err != nil {
		t.Fatal(err)
	}

	clientTLS, err := controlTransportTLS(
		clientCert, roots, serverPin, false, "localhost",
	)
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	handler := func(
		context.Context,
		controlTransportRequest,
	) error {
		return nil
	}

	finished := make(chan error, 1)

	go func() {
		finished <- controlServeListener(
			ctx, listener, serverTLS,
			handler, supervisor,
		)
	}()

	dial, err := controlSessionTCPDial(
		listener.Addr().String(),
		clientTLS,
		handler,
	)
	if err != nil {
		t.Fatal(err)
	}

	first, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	if err := supervisor.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}

	req := controlSessionTestRequest(t)

	if err := supervisor.Call(ctx, req); err != nil {
		t.Fatal(err)
	}

	if err := first.Call(ctx, req); err != nil {
		t.Fatal(err)
	}

	// Reject a second connection while the first is active.
	duplicate, err := dial(ctx)

	if err == nil {
		duplicate.Close()
		t.Fatal("duplicate connection accepted")
	}

	first.Close()

	for supervisor.Connected() {
		if err := controlSessionPause(
			ctx, 10*time.Millisecond,
		); err != nil {
			t.Fatal(err)
		}
	}

	second, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	if err := supervisor.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}

	if err := supervisor.Call(ctx, req); err != nil {
		t.Fatal(err)
	}

	cancel()

	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected shutdown: %v", err)
		}

	case <-time.After(2 * time.Second):
		t.Fatal("listener failed to stop")
	}

	if supervisor.Connected() {
		t.Fatal("session survived listener shutdown")
	}
}

func TestControlListenerCancelPendingHandshake(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	serverCert, _, roots, _, clientPin :=
		controlTransportTestPKI(t)

	cfg, err := controlTransportTLS(
		serverCert, roots, clientPin, true, "",
	)
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	finished := make(chan error, 1)

	go func() {
		finished <- controlServeListener(
			ctx,
			listener,
			cfg,
			func(
				context.Context,
				controlTransportRequest,
			) error {
				return nil
			},
			supervisor,
		)
	}()

	raw, err := net.DialTimeout(
		"tcp", listener.Addr().String(),
		time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	// No TLS handshake is sent.
	time.Sleep(30 * time.Millisecond)

	cancel()

	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected shutdown: %v", err)
		}

	case <-time.After(2 * time.Second):
		t.Fatal("pending handshake blocked shutdown")
	}
}
