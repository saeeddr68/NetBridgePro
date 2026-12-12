package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestNativeTransactionCommit(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config")
	file := filepath.Join(dir, "config.json")

	err := runNativeTransaction(
		func(tx *nativeTransaction) error {
			if err := tx.createDir(dir, 0700); err != nil {
				return err
			}

			return tx.createFile(
				file,
				[]byte("configuration"),
				0600,
			)
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(file)

	if err != nil || string(data) != "configuration" {
		t.Fatal("committed file invalid")
	}
}

func TestNativeTransactionRollback(t *testing.T) {
	root := t.TempDir()
	failure := errors.New("injected failure")

	for failAt := 1; failAt <= 4; failAt++ {
		dir := filepath.Join(root, "installation")

		err := runNativeTransaction(
			func(tx *nativeTransaction) error {
				if err := tx.createDir(dir, 0700); err != nil {
					return err
				}

				if failAt == 1 {
					return failure
				}

				names := []string{
					"config.json",
					"node.key",
					"node.crt",
				}

				for i, name := range names {
					if err := tx.createFile(
						filepath.Join(dir, name),
						[]byte("test"),
						0600,
					); err != nil {
						return err
					}

					if failAt == i+2 {
						return failure
					}
				}

				return nil
			},
		)

		if !errors.Is(err, failure) {
			t.Fatalf("failure %d: %v", failAt, err)
		}

		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatalf("rollback incomplete at %d", failAt)
		}
	}
}

func TestNativeTransactionExistingFile(t *testing.T) {
	root := t.TempDir()

	existing := filepath.Join(root, "existing")
	temporary := filepath.Join(root, "temporary")

	if err := os.WriteFile(
		existing,
		[]byte("original"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	err := runNativeTransaction(
		func(tx *nativeTransaction) error {
			if err := tx.createFile(
				temporary,
				[]byte("temporary"),
				0600,
			); err != nil {
				return err
			}

			return tx.createFile(
				existing,
				[]byte("overwrite"),
				0600,
			)
		},
	)

	if err == nil {
		t.Fatal("existing file overwritten")
	}

	data, err := os.ReadFile(existing)

	if err != nil || string(data) != "original" {
		t.Fatal("original file damaged")
	}

	if _, err := os.Lstat(temporary); !os.IsNotExist(err) {
		t.Fatal("temporary file not rolled back")
	}
}

func TestNativeTransactionReverseOrder(t *testing.T) {
	tx := &nativeTransaction{}
	var order []int

	for i := 1; i <= 3; i++ {
		value := i

		if err := tx.addUndo(
			"test",
			func() error {
				order = append(order, value)
				return nil
			},
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := tx.rollback(); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(order, []int{3, 2, 1}) {
		t.Fatalf("wrong rollback order: %v", order)
	}
}

func TestNativeTransactionRollbackErrors(t *testing.T) {
	failure := errors.New("cleanup failure")
	completed := false

	tx := &nativeTransaction{}

	if err := tx.addUndo(
		"second",
		func() error {
			completed = true
			return nil
		},
	); err != nil {
		t.Fatal(err)
	}

	if err := tx.addUndo(
		"first",
		func() error {
			return failure
		},
	); err != nil {
		t.Fatal(err)
	}

	if err := tx.rollback(); !errors.Is(err, failure) {
		t.Fatal("rollback failure lost")
	}

	if !completed {
		t.Fatal("remaining rollback not executed")
	}
}

func TestNativeTransactionReplacementProtection(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file")
	moved := filepath.Join(root, "moved")

	tx := &nativeTransaction{}

	if err := tx.createFile(
		path,
		[]byte("original"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		path,
		[]byte("replacement"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := tx.rollback(); err == nil {
		t.Fatal("replaced path not detected")
	}

	data, err := os.ReadFile(path)

	if err != nil || string(data) != "replacement" {
		t.Fatal("replacement file damaged")
	}
}

func TestNativeInstallLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "install.lock")

	err := nativeWithInstallLock(path, func() error {
		nested := nativeWithInstallLock(
			path,
			func() error {
				return nil
			},
		)

		if nested == nil {
			t.Fatal("concurrent lock accepted")
		}

		return nil
	})

	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("lock not released")
	}

	if err := nativeWithInstallLock(
		path,
		func() error {
			return nil
		},
	); err != nil {
		t.Fatal("lock cannot be reused")
	}
}

func TestNativeInstallLockFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "install.lock")
	failure := errors.New("installation failed")

	err := nativeWithInstallLock(path, func() error {
		return failure
	})

	if !errors.Is(err, failure) {
		t.Fatal("installation error lost")
	}

	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("failed installation left lock")
	}
}

func TestNativeTransactionSymlinkParent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux filesystem test")
	}

	root := t.TempDir()
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")

	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	err := runNativeTransaction(
		func(tx *nativeTransaction) error {
			return tx.createFile(
				filepath.Join(link, "file"),
				[]byte("test"),
				0600,
			)
		},
	)

	if err == nil {
		t.Fatal("symlink parent accepted")
	}

	if _, err := os.Lstat(
		filepath.Join(real, "file"),
	); !os.IsNotExist(err) {
		t.Fatal("symlink destination modified")
	}
}
