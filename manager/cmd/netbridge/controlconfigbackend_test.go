package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testControlConfigBackend(
	t *testing.T,
) (*controlConfigBackend, []byte, []byte, *bool) {
	t.Helper()

	original, _ := managedEditorPair()

	candidate, err := editManagedPortConfig(
		original,
		managedEditorRequest(portEditAdd),
	)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	state := filepath.Join(root, "state")

	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(root, "config.json")

	if err := os.WriteFile(
		config, original, 0600,
	); err != nil {
		t.Fatal(err)
	}

	fail := false

	hooks := controlConfigHooks{
		Validate: func(
			_ context.Context, path string,
		) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}

			_, err = parseManagedPorts(data)
			return err
		},
		Activate: func(context.Context) error {
			if fail {
				return errors.New("activation failure")
			}
			return nil
		},
		Health: func(context.Context) error {
			return nil
		},
	}

	backend, err := newControlConfigBackend(
		state, config, hooks,
	)
	if err != nil {
		t.Fatal(err)
	}

	return backend, original, candidate, &fail
}

func TestControlConfigBackendLifecycle(t *testing.T) {
	ctx := context.Background()

	b, original, candidate, _ :=
		testControlConfigBackend(t)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if err := b.Stage(ctx, id, candidate); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(b.configPath)
	if err != nil || !bytes.Equal(current, original) {
		t.Fatal("stage changed live configuration")
	}

	if err := b.Activate(ctx, id); err != nil {
		t.Fatal(err)
	}

	current, err = os.ReadFile(b.configPath)
	if err != nil || !bytes.Equal(current, candidate) {
		t.Fatal("candidate not installed")
	}

	if err := b.Check(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := b.Finalize(ctx, id); err != nil {
		t.Fatal(err)
	}
}

func TestControlConfigBackendRecovery(t *testing.T) {
	ctx := context.Background()

	b, original, candidate, fail :=
		testControlConfigBackend(t)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if err := b.Stage(ctx, id, candidate); err != nil {
		t.Fatal(err)
	}

	*fail = true

	if b.Activate(ctx, id) == nil {
		t.Fatal("activation failure concealed")
	}

	*fail = false

	reopened, err := newControlConfigBackend(
		b.dir, b.configPath, b.hooks,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := reopened.Restore(ctx, id); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(b.configPath)

	if err != nil || !bytes.Equal(current, original) {
		t.Fatal("original configuration not restored")
	}

	if err := reopened.Restore(ctx, id); err != nil {
		t.Fatal("rollback retry failed", err)
	}
}

func TestControlConfigBackendProtectedFields(t *testing.T) {
	b, original, _, _ :=
		testControlConfigBackend(t)

	object, err := controlConfigObject(original)
	if err != nil {
		t.Fatal(err)
	}

	object["remote"] = "127.0.0.1:12345"

	path := filepath.Join(t.TempDir(), "changed.json")

	if err := controlParticipantAtomicWrite(
		path, object,
	); err != nil {
		t.Fatal(err)
	}

	changed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if b.Stage(
		context.Background(), id, changed,
	) == nil {
		t.Fatal("protected field change accepted")
	}
}

func TestControlConfigBackendExternalChange(t *testing.T) {
	ctx := context.Background()

	b, original, candidate, _ :=
		testControlConfigBackend(t)

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if err := b.Stage(ctx, id, candidate); err != nil {
		t.Fatal(err)
	}

	external := append(
		append([]byte(nil), original...), '\n',
	)

	if err := os.WriteFile(
		b.configPath, external, 0600,
	); err != nil {
		t.Fatal(err)
	}

	if b.Activate(ctx, id) == nil {
		t.Fatal("external change overwritten")
	}

	if b.Restore(ctx, id) == nil {
		t.Fatal("rollback overwrote external change")
	}

	current, err := os.ReadFile(b.configPath)

	if err != nil || !bytes.Equal(current, external) {
		t.Fatal("external configuration lost")
	}
}

func TestControlConfigBackendDuplicateKeys(t *testing.T) {
	for _, data := range []string{
		`{"role":"server","role":"client"}`,
		`{"role":"server","Role":"client"}`,
		`{"nested":{"x":1,"x":2}}`,
		`{"x":1} {"x":2}`,
	} {
		if _, err := controlConfigObject(
			[]byte(data),
		); err == nil {
			t.Fatal("ambiguous JSON accepted")
		}
	}
}

func TestControlConfigBackendParticipant(t *testing.T) {
	ctx := context.Background()

	b, original, candidate, _ :=
		testControlConfigBackend(t)

	p, err := newDurableControlParticipant(
		t.TempDir(), "Server", b,
	)
	if err != nil {
		t.Fatal(err)
	}

	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	if err := p.Prepare(ctx, id, candidate); err != nil {
		t.Fatal(err)
	}

	if err := p.Apply(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := p.Verify(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := p.Rollback(ctx, id); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(b.configPath)

	if err != nil || !bytes.Equal(current, original) {
		t.Fatal("participant rollback failed")
	}
}
