package main

import (
	"context"
	"errors"
	"os"
	"testing"
)

type participantBackendTest struct {
	stage      int
	activate   int
	restore    int
	finalize   int
	failCommit bool
	failApply  bool
}

func (b *participantBackendTest) Stage(
	context.Context, string, []byte,
) error {
	b.stage++
	return nil
}

func (b *participantBackendTest) Activate(
	context.Context, string,
) error {
	b.activate++

	if b.failApply {
		return errors.New("activation failed")
	}

	return nil
}

func (b *participantBackendTest) Check(
	context.Context, string,
) error {
	return nil
}

func (b *participantBackendTest) Restore(
	context.Context, string,
) error {
	b.restore++
	return nil
}

func (b *participantBackendTest) Finalize(
	context.Context, string,
) error {
	b.finalize++

	if b.failCommit {
		return errors.New("finalization failed")
	}

	return nil
}

func testDurableParticipant(
	t *testing.T, role string,
	backend *participantBackendTest,
) *durableControlParticipant {
	t.Helper()

	p, err := newDurableControlParticipant(
		t.TempDir(), role, backend,
	)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDurableControlParticipantReplay(t *testing.T) {
	ctx := context.Background()
	backend := &participantBackendTest{}
	p := testDurableParticipant(t, "Server", backend)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	a, b := managedEditorPair()

	if p.Apply(ctx, id) == nil {
		t.Fatal("apply before prepare accepted")
	}

	if p.Prepare(ctx, id, b) == nil {
		t.Fatal("wrong role accepted")
	}

	for i := 0; i < 5; i++ {
		if err := p.Prepare(ctx, id, a); err != nil {
			t.Fatal(err)
		}
	}

	if backend.stage != 1 {
		t.Fatal("prepare replay repeated staging")
	}

	if p.Commit(ctx, id) == nil {
		t.Fatal("premature commit accepted")
	}

	for i := 0; i < 5; i++ {
		if err := p.Apply(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	if backend.activate != 1 {
		t.Fatal("apply replay repeated activation")
	}

	if err := p.Verify(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := p.Commit(ctx, id); err != nil {
		t.Fatal(err)
	}

	reopened, err := newDurableControlParticipant(
		p.dir, "Server", backend,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := reopened.Commit(ctx, id); err != nil {
		t.Fatal(err)
	}

	if backend.finalize != 1 {
		t.Fatal("commit replay repeated finalization")
	}

	if reopened.Rollback(ctx, id) == nil {
		t.Fatal("committed transaction rolled back")
	}
}

func TestDurableControlParticipantTombstone(t *testing.T) {
	ctx := context.Background()
	backend := &participantBackendTest{}
	p := testDurableParticipant(t, "Server", backend)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if err := p.Rollback(ctx, id); err != nil {
		t.Fatal(err)
	}

	a, _ := managedEditorPair()

	if p.Prepare(ctx, id, a) == nil {
		t.Fatal("aborted transaction resurrected")
	}

	if backend.stage != 0 {
		t.Fatal("aborted transaction reached backend")
	}
}

func TestDurableControlParticipantPending(t *testing.T) {
	ctx := context.Background()
	backend := &participantBackendTest{}
	p := testDurableParticipant(t, "Server", backend)

	first, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	second, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	a, _ := managedEditorPair()

	if err := p.Prepare(ctx, first, a); err != nil {
		t.Fatal(err)
	}

	if p.Prepare(ctx, second, a) == nil {
		t.Fatal("concurrent transaction accepted")
	}

	if err := p.Rollback(ctx, first); err != nil {
		t.Fatal(err)
	}

	if err := p.Prepare(ctx, second, a); err != nil {
		t.Fatal(err)
	}
}

func TestControlDecisionRecovery(t *testing.T) {
	ctx := context.Background()

	ib := &participantBackendTest{
		failCommit: true,
	}

	fb := &participantBackendTest{}

	iran := testDurableParticipant(t, "Server", ib)
	foreign := testDurableParticipant(t, "Client", fb)

	a, b := managedEditorPair()

	c := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	id, err := c.Execute(ctx, iran, foreign, a, b)

	if err == nil {
		t.Fatal("commit failure concealed")
	}

	is, err := iran.read(id)
	if err != nil || is.Phase != "committing" {
		t.Fatal("Iran commit state lost", err)
	}

	fs, err := foreign.read(id)
	if err != nil || fs.Phase != "committed" {
		t.Fatal("foreign commit state lost", err)
	}

	if _, err := c.Execute(
		ctx, iran, foreign, a, b,
	); err == nil {
		t.Fatal("new operation accepted during recovery")
	}

	if iran.Rollback(ctx, id) == nil {
		t.Fatal("commit decision reversed")
	}

	ib.failCommit = false

	reopened := &controlDecisionCoordinator{
		dir: c.dir,
	}

	if err := reopened.Recover(
		ctx, iran, foreign,
	); err != nil {
		t.Fatal(err)
	}

	is, err = iran.read(id)
	if err != nil || is.Phase != "committed" {
		t.Fatal("commit recovery failed", err)
	}

	if fb.finalize != 1 {
		t.Fatal("foreign finalization repeated")
	}

	if _, err := os.Stat(c.path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("decision was not cleared")
	}
}

func TestControlDecisionAbortRecovery(t *testing.T) {
	ctx := context.Background()

	ib := &participantBackendTest{
		failApply: true,
	}
	fb := &participantBackendTest{}

	iran := testDurableParticipant(t, "Server", ib)
	foreign := testDurableParticipant(t, "Client", fb)

	a, b := managedEditorPair()

	c := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	id, err := c.Execute(ctx, iran, foreign, a, b)

	if err == nil {
		t.Fatal("activation failure concealed")
	}

	if err := c.Recover(
		ctx, iran, foreign,
	); err != nil {
		t.Fatal(err)
	}

	for _, p := range []*durableControlParticipant{
		iran, foreign,
	} {
		state, err := p.read(id)

		if err != nil || state.Phase != "rolled_back" {
			t.Fatal("abort recovery failed", err)
		}
	}

	if ib.finalize != 0 || fb.finalize != 0 {
		t.Fatal("aborted operation committed")
	}
}

func TestControlDecisionMTLS(t *testing.T) {
	ctx := context.Background()

	ib := &participantBackendTest{}
	fb := &participantBackendTest{}

	iran := testDurableParticipant(t, "Server", ib)
	foreign := testDurableParticipant(t, "Client", fb)

	remoteIran := startControlPeerTest(t, iran)
	remoteForeign := startControlPeerTest(t, foreign)

	a, b := managedEditorPair()

	c := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	id, err := c.Execute(
		ctx, remoteIran, remoteForeign, a, b,
	)

	if err != nil {
		t.Fatal(err)
	}

	for _, p := range []*durableControlParticipant{
		iran, foreign,
	} {
		state, err := p.read(id)

		if err != nil || state.Phase != "committed" {
			t.Fatal("remote commit missing", err)
		}
	}
}
