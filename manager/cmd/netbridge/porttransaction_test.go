package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func portTransactionFixture(
	t *testing.T,
) (portConfigTransaction, []byte) {
	t.Helper()

	dir := t.TempDir()

	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}

	original := []byte(managedIranFixture)

	candidate, err := editManagedPortConfig(
		original,
		managedEditorRequest(portEditAdd),
	)

	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "config.json")

	if err := os.WriteFile(
		path, original, 0600,
	); err != nil {
		t.Fatal(err)
	}

	return portConfigTransaction{
		Path:           path,
		ExpectedSHA256: portConfigDigest(original),
		Candidate:      candidate,
	}, original
}

func portTransactionValidate(
	path string,
) error {
	data, err := os.ReadFile(path)

	if err != nil {
		return err
	}

	_, err = parseManagedPorts(data)
	return err
}

func portTransactionOK() error {
	return nil
}

func assertPortTransactionContent(
	t *testing.T,
	path string,
	expected []byte,
) {
	t.Helper()

	actual, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(actual, expected) {
		t.Fatal("unexpected configuration content")
	}
}

func TestManagedTransactionSuccess(t *testing.T) {
	request, original := portTransactionFixture(t)

	calls := 0

	receipt, err := applyPortConfigTransaction(
		request,
		portTransactionValidate,
		func() error {
			calls++
			return nil
		},
		os.Rename,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !receipt.Applied ||
		receipt.Restored ||
		calls != 1 {
		t.Fatal("unexpected transaction receipt")
	}

	assertPortTransactionContent(
		t, request.Path, request.Candidate,
	)

	assertPortTransactionContent(
		t, receipt.BackupPath, original,
	)
}

func TestManagedTransactionStale(t *testing.T) {
	request, original := portTransactionFixture(t)

	request.ExpectedSHA256 = portConfigDigest(
		[]byte("stale"),
	)

	_, err := applyPortConfigTransaction(
		request,
		portTransactionValidate,
		func() error {
			t.Fatal("unexpected activation")
			return nil
		},
		os.Rename,
	)

	if err == nil {
		t.Fatal("stale configuration accepted")
	}

	assertPortTransactionContent(
		t, request.Path, original,
	)
}

func TestManagedTransactionValidationFailure(t *testing.T) {
	request, original := portTransactionFixture(t)

	receipt, err := applyPortConfigTransaction(
		request,
		func(path string) error {
			if path != request.Path {
				return fmt.Errorf("candidate rejected")
			}
			return nil
		},
		portTransactionOK,
		os.Rename,
	)

	if err == nil || receipt.Applied {
		t.Fatal("invalid candidate applied")
	}

	assertPortTransactionContent(
		t, request.Path, original,
	)
}

func TestManagedTransactionRollback(t *testing.T) {
	request, original := portTransactionFixture(t)

	calls := 0

	receipt, err := applyPortConfigTransaction(
		request,
		portTransactionValidate,
		func() error {
			calls++

			if calls == 1 {
				return fmt.Errorf("activation failed")
			}

			return nil
		},
		os.Rename,
	)

	if err == nil ||
		receipt.Applied ||
		!receipt.Restored ||
		calls != 2 {
		t.Fatal("rollback was not confirmed")
	}

	assertPortTransactionContent(
		t, request.Path, original,
	)

	assertPortTransactionContent(
		t, receipt.BackupPath, original,
	)
}

func TestManagedTransactionRecoveryFailure(t *testing.T) {
	request, original := portTransactionFixture(t)

	receipt, err := applyPortConfigTransaction(
		request,
		portTransactionValidate,
		func() error {
			return fmt.Errorf("service unavailable")
		},
		os.Rename,
	)

	if err == nil || !receipt.Restored {
		t.Fatal("recovery failure not reported")
	}

	assertPortTransactionContent(
		t, request.Path, original,
	)
}

func TestManagedTransactionReplaceFailure(t *testing.T) {
	request, original := portTransactionFixture(t)

	receipt, err := applyPortConfigTransaction(
		request,
		portTransactionValidate,
		func() error {
			t.Fatal("unexpected activation")
			return nil
		},
		func(string, string) error {
			return fmt.Errorf("replacement failed")
		},
	)

	if err == nil || receipt.Applied {
		t.Fatal("replacement failure ignored")
	}

	assertPortTransactionContent(
		t, request.Path, original,
	)

	assertPortTransactionContent(
		t, receipt.BackupPath, original,
	)
}

func TestManagedTransactionRollbackConflict(t *testing.T) {
	request, original := portTransactionFixture(t)

	external := []byte("external modification")

	receipt, err := applyPortConfigTransaction(
		request,
		portTransactionValidate,
		func() error {
			if err := os.WriteFile(
				request.Path, external, 0600,
			); err != nil {
				t.Fatal(err)
			}

			return fmt.Errorf("activation failed")
		},
		os.Rename,
	)

	if err == nil || receipt.Restored {
		t.Fatal("rollback conflict ignored")
	}

	assertPortTransactionContent(
		t, request.Path, external,
	)

	assertPortTransactionContent(
		t, receipt.BackupPath, original,
	)
}
