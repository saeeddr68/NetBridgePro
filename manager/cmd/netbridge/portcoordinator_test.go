package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type coordinatorMock struct {
	name         string
	fail         string
	log          *[]string
	rollbackFail bool
}

func (m *coordinatorMock) step(s string) error {
	*m.log = append(*m.log, m.name+":"+s)
	if m.fail == s {
		return errors.New("injected failure")
	}
	return nil
}

func (m *coordinatorMock) Prepare(
	_ context.Context, _ string, _ []byte,
) error {
	return m.step("prepare")
}

func (m *coordinatorMock) Apply(
	_ context.Context, _ string,
) error {
	return m.step("apply")
}

func (m *coordinatorMock) Verify(
	_ context.Context, _ string,
) error {
	return m.step("verify")
}

func (m *coordinatorMock) Rollback(
	_ context.Context, _ string,
) error {
	if err := m.step("rollback"); err != nil {
		return err
	}
	if m.rollbackFail {
		return errors.New("recovery unavailable")
	}
	return nil
}

func TestPortCoordinatorSuccess(t *testing.T) {
	a, b := managedEditorPair()
	var log []string
	iran := &coordinatorMock{name: "iran", log: &log}
	foreign := &coordinatorMock{name: "foreign", log: &log}

	var c portCoordinator
	if err := c.Execute(context.Background(),
		"test-success", iran, foreign, a, b); err != nil {
		t.Fatal(err)
	}

	want := "foreign:prepare,iran:prepare," +
		"foreign:apply,iran:apply," +
		"foreign:verify,iran:verify"

	if strings.Join(log, ",") != want {
		t.Fatal(log)
	}
}

func TestPortCoordinatorFailures(t *testing.T) {
	for _, side := range []string{"iran", "foreign"} {
		for _, phase := range []string{
			"prepare", "apply", "verify",
		} {
			t.Run(side+"/"+phase, func(t *testing.T) {
				a, b := managedEditorPair()
				var log []string
				iran := &coordinatorMock{name: "iran", log: &log}
				foreign := &coordinatorMock{name: "foreign", log: &log}

				if side == "iran" {
					iran.fail = phase
				} else {
					foreign.fail = phase
				}

				var c portCoordinator
				err := c.Execute(context.Background(),
					"test-failure", iran, foreign, a, b)

				if err == nil {
					t.Fatal("failure ignored")
				}

				joined := strings.Join(log, ",")
				if !strings.Contains(joined, "foreign:rollback") {
					t.Fatal("client rollback missing", log)
				}

				if !(side == "foreign" && phase == "prepare") &&
					!strings.Contains(joined, "iran:rollback") {
					t.Fatal("server rollback missing", log)
				}
			})
		}
	}
}

func TestPortCoordinatorMismatch(t *testing.T) {
	a, b := managedEditorPair()
	b = []byte(strings.Replace(string(b),
		"127.0.0.1:443", "127.0.0.1:444", 1))

	var log []string
	iran := &coordinatorMock{name: "iran", log: &log}
	foreign := &coordinatorMock{name: "foreign", log: &log}

	var c portCoordinator
	if c.Execute(context.Background(),
		"test-mismatch", iran, foreign, a, b) == nil {
		t.Fatal("mismatch accepted")
	}
	if len(log) != 0 {
		t.Fatal("invalid transaction reached peers")
	}
}

func TestPortCoordinatorRollbackFailure(t *testing.T) {
	a, b := managedEditorPair()
	var log []string
	iran := &coordinatorMock{
		name: "iran", log: &log, fail: "apply",
		rollbackFail: true,
	}
	foreign := &coordinatorMock{name: "foreign", log: &log}

	var c portCoordinator
	err := c.Execute(context.Background(),
		"test-recovery", iran, foreign, a, b)

	if err == nil ||
		!strings.Contains(err.Error(), "rollback incomplete") {
		t.Fatal("rollback failure concealed")
	}

	if !strings.Contains(strings.Join(log, ","),
		"foreign:rollback") {
		t.Fatal("client rollback not attempted")
	}
}

func TestPortCoordinatorBusy(t *testing.T) {
	a, b := managedEditorPair()
	var log []string
	iran := &coordinatorMock{name: "iran", log: &log}
	foreign := &coordinatorMock{name: "foreign", log: &log}

	var c portCoordinator
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.Execute(context.Background(),
		"test-busy", iran, foreign, a, b) == nil {
		t.Fatal("concurrent transaction accepted")
	}

	if len(log) != 0 {
		t.Fatal("busy transaction reached peers")
	}
}

func TestPortCoordinatorCancelled(t *testing.T) {
	a, b := managedEditorPair()
	var log []string
	iran := &coordinatorMock{name: "iran", log: &log}
	foreign := &coordinatorMock{name: "foreign", log: &log}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var c portCoordinator
	if c.Execute(ctx, "test-cancel", iran, foreign, a, b) == nil {
		t.Fatal("cancelled transaction accepted")
	}

	if len(log) != 0 {
		t.Fatal("cancelled transaction reached peers")
	}
}
