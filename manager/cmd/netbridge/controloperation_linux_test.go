package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestControlOperationPendingDecision(t *testing.T) {
	root := t.TempDir()

	if err := controlOperationPending(root); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(root, "coordinator")

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "decision.json")

	if err := os.WriteFile(
		path, []byte("{}"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	if controlOperationPending(root) == nil {
		t.Fatal("pending decision bypassed")
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if err := controlOperationPending(root); err != nil {
		t.Fatal(err)
	}
}

func TestControlOperationPendingParticipant(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "participant")

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, id+".json")

	for _, phase := range []string{
		"staging", "prepared", "applying",
		"applied", "verified", "committing",
		"rolling_back", "committed", "rolled_back",
	} {
		state := controlParticipantState{
			ID:    id,
			Phase: phase,
		}

		if err := controlParticipantAtomicWrite(
			path, state,
		); err != nil {
			t.Fatal(err)
		}

		err := controlOperationPending(root)
		terminal := phase == "committed" ||
			phase == "rolled_back"

		if terminal && err != nil {
			t.Fatal(phase, err)
		}

		if !terminal && err == nil {
			t.Fatal("pending state bypassed", phase)
		}
	}
}
