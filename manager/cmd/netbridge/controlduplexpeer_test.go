package main

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

type duplexPeerTestCaller struct {
	requests []controlTransportRequest
	err      error
}

func (c *duplexPeerTestCaller) Call(
	_ context.Context,
	req controlTransportRequest,
) error {
	c.requests = append(c.requests, req)
	return c.err
}

func TestControlDuplexPeerValidation(t *testing.T) {
	if _, err := newControlDuplexPeer(nil); err == nil {
		t.Fatal("nil caller accepted")
	}

	caller := &duplexPeerTestCaller{}
	peer, err := newControlDuplexPeer(caller)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	if peer.Apply(ctx, "../invalid") == nil {
		t.Fatal("invalid ID accepted")
	}

	if len(caller.requests) != 0 {
		t.Fatal("invalid request reached transport")
	}

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if peer.Prepare(ctx, id, []byte("invalid")) == nil {
		t.Fatal("invalid config accepted")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	if peer.Status(cancelled, id) == nil {
		t.Fatal("cancelled request accepted")
	}

	caller.err = errors.New("transport unavailable")

	if peer.Status(ctx, id) == nil {
		t.Fatal("transport failure concealed")
	}
}

func TestControlDuplexPeerActions(t *testing.T) {
	caller := &duplexPeerTestCaller{}
	peer, err := newControlDuplexPeer(caller)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	config, _ := managedEditorPair()

	if err := peer.Prepare(ctx, id, config); err != nil {
		t.Fatal(err)
	}

	actions := []struct {
		name string
		run  func(context.Context, string) error
	}{
		{"apply", peer.Apply},
		{"verify", peer.Verify},
		{"commit", peer.Commit},
		{"rollback", peer.Rollback},
		{"status", peer.Status},
	}

	for _, action := range actions {
		if err := action.run(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	expected := []string{
		"prepare", "apply", "verify",
		"commit", "rollback", "status",
	}

	if len(caller.requests) != len(expected) {
		t.Fatal("incorrect request count")
	}

	for i, req := range caller.requests {
		if req.Action != expected[i] ||
			req.ID != id ||
			req.Version != 1 {
			t.Fatal("incorrect request")
		}

		if i > 0 && len(req.Config) != 0 {
			t.Fatal("unexpected configuration payload")
		}
	}
}

func TestControlDuplexPeerDurableTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 20*time.Second,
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

	iranBackend := &participantBackendTest{}
	foreignBackend := &participantBackendTest{}

	iran := testDurableParticipant(
		t, "Server", iranBackend,
	)

	foreign := testDurableParticipant(
		t, "Client", foreignBackend,
	)

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	type result struct {
		peer *controlDuplex
		err  error
	}

	ready := make(chan result, 1)

	go func() {
		d, err := newControlDuplex(
			ctx, a, serverTLS, true,
			controlParticipantHandler(iran),
		)
		ready <- result{d, err}
	}()

	client, err := newControlDuplex(
		ctx, b, clientTLS, false,
		controlParticipantHandler(foreign),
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

	remoteIran, err := newControlDuplexPeer(client)
	if err != nil {
		t.Fatal(err)
	}

	remoteForeign, err := newControlDuplexPeer(server.peer)
	if err != nil {
		t.Fatal(err)
	}

	coordinator := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	iranConfig, foreignConfig := managedEditorPair()

	id, err := coordinator.Execute(
		ctx,
		remoteIran,
		foreign,
		iranConfig,
		foreignConfig,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := remoteIran.Status(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := remoteForeign.Status(ctx, id); err != nil {
		t.Fatal(err)
	}

	if iranBackend.finalize != 1 ||
		foreignBackend.finalize != 1 {
		t.Fatal("transaction not committed on both peers")
	}

	if err := coordinator.Recover(
		ctx, remoteIran, foreign,
	); err != nil {
		t.Fatal(err)
	}
}
