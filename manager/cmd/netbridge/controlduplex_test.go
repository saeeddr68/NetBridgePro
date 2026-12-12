package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"testing"
	"time"
)

func TestControlDuplexRejectInvalidSettings(t *testing.T) {
	if _, err := newControlDuplex(
		context.Background(), nil, nil, true, nil,
	); err == nil {
		t.Fatal("invalid settings accepted")
	}
}

func TestControlDuplexConcurrentBothDirections(t *testing.T) {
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

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	type result struct {
		peer *controlDuplex
		err  error
	}

	ready := make(chan result, 1)

	handler := func(
		_ context.Context,
		req controlTransportRequest,
	) error {
		if req.Action != "status" {
			return errors.New("unexpected action")
		}
		return nil
	}

	go func() {
		d, err := newControlDuplex(
			ctx, a, serverTLS, true, handler,
		)
		ready <- result{d, err}
	}()

	client, err := newControlDuplex(
		ctx, b, clientTLS, false, handler,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	server := <-ready
	if server.err != nil {
		t.Fatal(server.err)
	}
	defer server.peer.Close()

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	req := controlTransportRequest{
		Version: 1,
		ID:      id,
		Action:  "status",
	}

	results := make(chan error, 2)

	go func() {
		results <- client.Call(ctx, req)
	}()

	go func() {
		results <- server.peer.Call(ctx, req)
	}()

	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}

	if client.conn.ConnectionState().Version != tls.VersionTLS13 {
		t.Fatal("incorrect TLS version")
	}
}
