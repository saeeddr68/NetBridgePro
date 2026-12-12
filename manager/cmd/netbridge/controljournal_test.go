package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func testControlJournal(
	t *testing.T,
) *controlJournalStore {
	t.Helper()

	store, err := controlOpenJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestControlJournalLifecycle(t *testing.T) {
	store := testControlJournal(t)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	a, b := managedEditorPair()

	if err := store.create(id, a, b); err != nil {
		t.Fatal(err)
	}

	if store.create(id, a, b) == nil {
		t.Fatal("duplicate ID accepted")
	}

	if store.advance(id, "committed") == nil {
		t.Fatal("invalid transition accepted")
	}

	if err := store.advance(
		id, "executing",
	); err != nil {
		t.Fatal(err)
	}

	reopened, err := controlOpenJournal(store.dir)
	if err != nil {
		t.Fatal(err)
	}

	pending, err := reopened.pending()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending recovery lost: %v", err)
	}

	if pending[0].IranSHA != controlDigest(a) ||
		pending[0].ForeignSHA != controlDigest(b) {
		t.Fatal("configuration digest mismatch")
	}

	if err := reopened.advance(
		id, "committed",
	); err != nil {
		t.Fatal(err)
	}

	pending, err = reopened.pending()
	if err != nil || len(pending) != 0 {
		t.Fatal("committed operation remains pending")
	}

	if reopened.advance(id, "executing") == nil {
		t.Fatal("committed transaction replay accepted")
	}
}

func TestControlJournalRejectInvalidID(t *testing.T) {
	store := testControlJournal(t)

	for _, id := range []string{
		"", "../escape", "/tmp/file",
		"invalid", "ABCDEF",
	} {
		if store.create(id, nil, nil) == nil {
			t.Fatal("invalid ID accepted", id)
		}
	}
}

func TestControlJournalCorruption(t *testing.T) {
	store := testControlJournal(t)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if err := store.create(id, nil, nil); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(
		store.dir, id, "state.json",
	)

	if err := os.WriteFile(
		path, []byte("{broken"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := store.pending(); err == nil {
		t.Fatal("corrupt journal silently ignored")
	}
}

func TestControlJournalDurableSuccess(t *testing.T) {
	store := testControlJournal(t)
	a, b := managedEditorPair()

	var log []string
	iran := &coordinatorMock{name: "iran", log: &log}
	foreign := &coordinatorMock{name: "foreign", log: &log}

	d := durablePortCoordinator{store: store}

	id, err := d.Execute(
		context.Background(), iran, foreign, a, b,
	)
	if err != nil {
		t.Fatal(err)
	}

	record, err := store.read(id)
	if err != nil || record.Phase != "committed" {
		t.Fatal("successful transaction not committed")
	}
}

func TestControlJournalDurableFailure(t *testing.T) {
	store := testControlJournal(t)
	a, b := managedEditorPair()

	var log []string
	iran := &coordinatorMock{
		name: "iran", log: &log, fail: "apply",
	}
	foreign := &coordinatorMock{
		name: "foreign", log: &log,
	}

	d := durablePortCoordinator{store: store}

	id, err := d.Execute(
		context.Background(), iran, foreign, a, b,
	)

	if err == nil {
		t.Fatal("failure ignored")
	}

	record, err := store.read(id)
	if err != nil ||
		record.Phase != "recovery_required" {
		t.Fatal("recovery requirement not recorded")
	}

	reopened, err := controlOpenJournal(store.dir)
	if err != nil {
		t.Fatal(err)
	}

	second := durablePortCoordinator{store: reopened}
	before := len(log)

	if _, err := second.Execute(
		context.Background(), iran, foreign, a, b,
	); err == nil {
		t.Fatal("new operation accepted during recovery")
	}

	if len(log) != before {
		t.Fatal("blocked transaction contacted peers")
	}
}
