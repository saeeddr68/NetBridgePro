package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type controlPeerTestBackend struct {
	mu    sync.Mutex
	id    string
	phase string
	fail  string
	log   []string
}

func (b *controlPeerTestBackend) step(
	id, action string,
) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.log = append(b.log, action)

	if action == b.fail {
		return errors.New("injected failure")
	}

	if action == "prepare" && b.id == "" {
		b.id = id
		b.phase = "prepared"
		return nil
	}

	if id != b.id {
		return errors.New("unknown transaction")
	}

	switch action {
	case "apply":
		if b.phase == "prepared" {
			b.phase = "applied"
			return nil
		}
	case "verify":
		if b.phase == "applied" {
			b.phase = "verified"
			return nil
		}
	case "rollback":
		if b.phase != "committed" {
			b.phase = "rolled_back"
			return nil
		}
	case "commit":
		if b.phase == "verified" {
			b.phase = "committed"
			return nil
		}
	case "status":
		return nil
	}

	return errors.New("invalid transition")
}

func (b *controlPeerTestBackend) Prepare(
	_ context.Context, id string, _ []byte,
) error {
	return b.step(id, "prepare")
}

func (b *controlPeerTestBackend) Apply(
	_ context.Context, id string,
) error {
	return b.step(id, "apply")
}

func (b *controlPeerTestBackend) Verify(
	_ context.Context, id string,
) error {
	return b.step(id, "verify")
}

func (b *controlPeerTestBackend) Rollback(
	_ context.Context, id string,
) error {
	return b.step(id, "rollback")
}

func (b *controlPeerTestBackend) Commit(
	_ context.Context, id string,
) error {
	return b.step(id, "commit")
}

func (b *controlPeerTestBackend) Status(
	_ context.Context, id string,
) error {
	return b.step(id, "status")
}

func startControlPeerTest(
	t *testing.T,
	backend controlParticipant,
) *controlRemotePeer {
	t.Helper()

	server, client, roots, sp, cp :=
		controlTransportTestPKI(t)

	sc, err := controlTransportTLS(
		server, roots, cp, true, "",
	)
	if err != nil {
		t.Fatal(err)
	}

	cc, err := controlTransportTLS(
		client, roots, sp, false, "localhost",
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

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	done := make(chan struct{})

	go func() {
		defer close(done)
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}

			_ = controlTransportServe(
				ctx, raw, sc,
				controlParticipantHandler(backend),
			)
		}
	}()

	t.Cleanup(func() {
		cancel()
		listener.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("test listener did not stop")
		}
	})

	peer, err := newControlRemotePeer(
		listener.Addr().String(), cc,
	)
	if err != nil {
		t.Fatal(err)
	}

	return peer
}

func TestControlPeerCoordinator(t *testing.T) {
	for _, mode := range []string{
		"success", "iran_apply_failure",
		"foreign_verify_failure",
	} {
		t.Run(mode, func(t *testing.T) {
			iranBackend := &controlPeerTestBackend{}
			foreignBackend := &controlPeerTestBackend{}

			if mode == "iran_apply_failure" {
				iranBackend.fail = "apply"
			}
			if mode == "foreign_verify_failure" {
				foreignBackend.fail = "verify"
			}

			iran := startControlPeerTest(
				t, iranBackend,
			)
			foreign := startControlPeerTest(
				t, foreignBackend,
			)

			ctx, cancel := context.WithTimeout(
				context.Background(), 15*time.Second,
			)
			defer cancel()

			a, b := managedEditorPair()
			store := testControlJournal(t)

			coordinator := durablePortCoordinator{
				store: store,
			}

			id, err := coordinator.Execute(
				ctx, iran, foreign, a, b,
			)

			record, readErr := store.read(id)
			if readErr != nil {
				t.Fatal(readErr)
			}

			if mode == "success" {
				if err != nil ||
					record.Phase != "committed" {
					t.Fatalf("execution failed: %v", err)
				}

				// Explicit participant finalization.
				if err := foreign.Commit(ctx, id); err != nil {
					t.Fatal(err)
				}
				if err := iran.Commit(ctx, id); err != nil {
					t.Fatal(err)
				}

				if err := iran.Status(ctx, id); err != nil {
					t.Fatal(err)
				}
				if err := foreign.Status(ctx, id); err != nil {
					t.Fatal(err)
				}

				for _, backend := range []*controlPeerTestBackend{
					iranBackend, foreignBackend,
				} {
					backend.mu.Lock()
					phase := backend.phase
					backend.mu.Unlock()

					if phase != "committed" {
						t.Fatal("participant not finalized")
					}
				}
			} else {
				if err == nil ||
					record.Phase != "recovery_required" {
					t.Fatal("failure not recorded")
				}

				for _, backend := range []*controlPeerTestBackend{
					iranBackend, foreignBackend,
				} {
					backend.mu.Lock()
					phase := backend.phase
					log := strings.Join(backend.log, ",")
					backend.mu.Unlock()

					if phase != "rolled_back" ||
						!strings.Contains(log, "rollback") {
						t.Fatal("rollback missing", log)
					}
				}
			}
		})
	}
}

func TestControlPeerInvalidTransition(t *testing.T) {
	backend := &controlPeerTestBackend{}
	peer := startControlPeerTest(t, backend)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	if peer.Apply(ctx, id) == nil {
		t.Fatal("apply without prepare accepted")
	}

	a, _ := managedEditorPair()

	if err := peer.Prepare(ctx, id, a); err != nil {
		t.Fatal(err)
	}

	if peer.Commit(ctx, id) == nil {
		t.Fatal("premature commit accepted")
	}

	if err := peer.Rollback(ctx, id); err != nil {
		t.Fatal(err)
	}

	if peer.Apply(ctx, id) == nil {
		t.Fatal("rolled back transaction reapplied")
	}
}

func TestControlPeerRejectInsecureTLS(t *testing.T) {
	_, client, roots, sp, _ :=
		controlTransportTestPKI(t)

	cfg, err := controlTransportTLS(
		client, roots, sp, false, "localhost",
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []*tls.Config{
		nil,
		{},
		{InsecureSkipVerify: true},
	} {
		if _, err := newControlRemotePeer(
			"127.0.0.1:12345", bad,
		); err == nil {
			t.Fatal("insecure configuration accepted")
		}
	}

	if _, err := newControlRemotePeer(
		"invalid-address", cfg,
	); err == nil {
		t.Fatal("invalid address accepted")
	}

	cfg.InsecureSkipVerify = true

	if _, err := newControlRemotePeer(
		"127.0.0.1:12345", cfg,
	); err == nil {
		t.Fatal("verification bypass accepted")
	}
}
