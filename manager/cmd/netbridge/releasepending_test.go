package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPendingReleaseGuard(t *testing.T) {
	store := t.TempDir()
	current := filepath.Join(store, "current")
	other := filepath.Join(store, "other")
	for _, p := range []string{current, other} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if guardPendingReleaseStages(store, current) == nil {
		t.Fatal("unresolved stage accepted")
	}
	j := releaseJournalFixture(t)
	j.Stage = "other"
	j.Phase = "checking"
	write := func() {
		data, err := encodeReleaseJournal(j)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(other, "journal.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if guardPendingReleaseStages(store, current) == nil {
		t.Fatal("pending stage accepted")
	}
	j.Phase = "committed"
	write()
	if err := guardPendingReleaseStages(store, current); err != nil {
		t.Fatal(err)
	}
}
func TestJournalBinaryBinding(t *testing.T) {
	request, dir, key := releaseApplyFixture(t)
	stage, err := loadVerifiedReleaseStage(request, dir, key)
	if err != nil {
		t.Fatal(err)
	}
	j, err := newReleaseJournal(request, dir, stage)
	if err != nil {
		t.Fatal(err)
	}
	request.CurrentBinary = filepath.Join(filepath.Dir(request.CurrentBinary), "other")
	if validateReleaseJournal(j, request, dir, stage) == nil {
		t.Fatal("different binary accepted")
	}
}
