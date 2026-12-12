package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestControlProcessLockExclusive(t *testing.T) {
	dir := t.TempDir()

	release, err := controlAcquireProcessLock(dir)
	if err != nil {
		t.Fatal(err)
	}

	second, err := controlAcquireProcessLock(dir)
	if err == nil {
		second()
		release()
		t.Fatal("second lock accepted")
	}

	release()

	third, err := controlAcquireProcessLock(dir)
	if err != nil {
		t.Fatal("lock not released", err)
	}

	third()
}

func TestControlProcessLockChild(t *testing.T) {
	dir := os.Getenv("NBP_CONTROL_LOCK_TEST_DIR")
	if dir == "" {
		return
	}

	release, err := controlAcquireProcessLock(dir)
	if err != nil {
		os.Exit(17)
	}

	release()
	os.Exit(0)
}

func TestControlProcessLockAcrossProcesses(t *testing.T) {
	dir := t.TempDir()

	release, err := controlAcquireProcessLock(dir)
	if err != nil {
		t.Fatal(err)
	}

	run := func() error {
		cmd := exec.Command(
			os.Args[0],
			"-test.run=^TestControlProcessLockChild$",
		)
		cmd.Env = append(
			os.Environ(),
			"NBP_CONTROL_LOCK_TEST_DIR="+dir,
		)
		return cmd.Run()
	}

	err = run()
	release()

	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 17 {
		t.Fatal("child bypassed occupied lock", err)
	}

	if err := run(); err != nil {
		t.Fatal("released lock unavailable", err)
	}
}

func TestControlProcessLockParticipant(t *testing.T) {
	backend := &participantBackendTest{}

	p := testDurableParticipant(
		t, "Server", backend,
	)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	release, err := controlAcquireProcessLock(p.dir)
	if err != nil {
		t.Fatal(err)
	}

	a, _ := managedEditorPair()

	err = p.Prepare(
		context.Background(), id, a,
	)

	release()

	if err == nil || backend.stage != 0 {
		t.Fatal("participant bypassed lock")
	}

	if err := p.Prepare(
		context.Background(), id, a,
	); err != nil {
		t.Fatal(err)
	}
}

func TestControlProcessLockCoordinator(t *testing.T) {
	c := &controlDecisionCoordinator{
		dir: t.TempDir(),
	}

	iran := testDurableParticipant(
		t, "Server", &participantBackendTest{},
	)

	foreign := testDurableParticipant(
		t, "Client", &participantBackendTest{},
	)

	release, err := controlAcquireProcessLock(c.dir)
	if err != nil {
		t.Fatal(err)
	}

	a, b := managedEditorPair()

	_, executeErr := c.Execute(
		context.Background(),
		iran, foreign, a, b,
	)

	recoverErr := c.Recover(
		context.Background(),
		iran, foreign,
	)

	release()

	if executeErr == nil || recoverErr == nil {
		t.Fatal("coordinator bypassed lock")
	}

	if _, err := os.Stat(c.path()); !os.IsNotExist(err) {
		t.Fatal("blocked transaction created decision")
	}
}

func TestControlProcessLockRejectDirectory(t *testing.T) {
	dir := t.TempDir()

	if err := os.Mkdir(
		filepath.Join(dir, ".control.lock"), 0700,
	); err != nil {
		t.Fatal(err)
	}

	release, err := controlAcquireProcessLock(dir)
	if err == nil {
		release()
		t.Fatal("directory accepted as lock file")
	}
}

func TestControlProcessLockDirectorySync(t *testing.T) {
	if err := controlSyncDirectory(
		t.TempDir(),
	); err != nil {
		t.Fatal(err)
	}
}
