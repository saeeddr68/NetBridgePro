package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"testing"
)

func TestControlFinalSecurityDuplicateFrames(t *testing.T) {
	for _, payload := range []string{
		`{"version":1,"version":1,"id":"x","action":"status"}`,
		`{"version":1,"Version":1,"id":"x","action":"status"}`,
		`{"version":1,"id":"x","action":"status","action":"commit"}`,
		`{"version":1,"id":"x","action":"status"} {}`,
	} {
		var frame bytes.Buffer

		if err := binary.Write(
			&frame,
			binary.BigEndian,
			uint32(len(payload)),
		); err != nil {
			t.Fatal(err)
		}

		frame.WriteString(payload)

		var req controlTransportRequest

		if err := controlTransportRead(
			&frame, &req,
		); err == nil {
			t.Fatal("ambiguous frame accepted")
		}
	}
}

func TestControlFinalSecurityAmbiguousDecision(t *testing.T) {
	ctx := context.Background()

	c := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	iranBackend := &participantBackendTest{}
	foreignBackend := &participantBackendTest{}

	iran := testDurableParticipant(
		t, "Server", iranBackend,
	)

	foreign := testDurableParticipant(
		t, "Client", foreignBackend,
	)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte(
		`{"id":"` + id + `","decision":"abort","decision":"commit"}`,
	)

	if err := os.WriteFile(
		c.path(), payload, 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := c.Recover(
		ctx, iran, foreign,
	); err == nil {
		t.Fatal("ambiguous decision accepted")
	}

	if iranBackend.finalize != 0 ||
		foreignBackend.finalize != 0 {
		t.Fatal("ambiguous decision reached backend")
	}

	if _, err := os.Stat(c.path()); err != nil {
		t.Fatal("invalid decision was discarded")
	}
}

func TestControlFinalSecurityAmbiguousParticipant(t *testing.T) {
	backend := &participantBackendTest{}

	p := testDurableParticipant(
		t, "Server", backend,
	)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	path, err := p.path(id)
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte(
		`{"id":"` + id + `","phase":"prepared","phase":"verified","digest":""}`,
	)

	if err := os.WriteFile(
		path, payload, 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := p.Commit(
		context.Background(), id,
	); err == nil {
		t.Fatal("ambiguous participant state accepted")
	}

	if backend.finalize != 0 {
		t.Fatal("invalid state reached backend")
	}
}
