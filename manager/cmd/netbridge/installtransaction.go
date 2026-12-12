package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type nativeUndo struct {
	name string
	run  func() error
}

type nativeTransaction struct {
	undo   []nativeUndo
	closed bool
}

func (tx *nativeTransaction) addUndo(
	name string,
	run func() error,
) error {
	if tx.closed {
		return fmt.Errorf("transaction closed")
	}

	if run == nil {
		return fmt.Errorf("missing rollback operation")
	}

	tx.undo = append(tx.undo, nativeUndo{
		name: name,
		run:  run,
	})

	return nil
}

func (tx *nativeTransaction) commit() error {
	if tx.closed {
		return fmt.Errorf("transaction closed")
	}

	tx.closed = true
	tx.undo = nil

	return nil
}

func (tx *nativeTransaction) rollback() error {
	if tx.closed {
		return nil
	}

	tx.closed = true

	var failures []error

	for i := len(tx.undo) - 1; i >= 0; i-- {
		step := tx.undo[i]

		if err := step.run(); err != nil {
			failures = append(
				failures,
				fmt.Errorf(
					"rollback %s: %w",
					step.name,
					err,
				),
			)
		}
	}

	tx.undo = nil

	return errors.Join(failures...)
}

func runNativeTransaction(
	work func(*nativeTransaction) error,
) (result error) {
	tx := &nativeTransaction{}

	defer func() {
		if !tx.closed {
			result = errors.Join(
				result,
				tx.rollback(),
			)
		}
	}()

	if work == nil {
		return fmt.Errorf("missing transaction work")
	}

	if err := work(tx); err != nil {
		return err
	}

	return tx.commit()
}

func nativeSafeParent(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("absolute path required")
	}

	parent := filepath.Dir(filepath.Clean(path))

	info, err := os.Lstat(parent)
	if err != nil {
		return err
	}

	if !info.IsDir() {
		return fmt.Errorf("invalid parent directory")
	}

	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}

	if !sameBundlePath(parent, resolved) {
		return fmt.Errorf("symlinked parent forbidden")
	}

	return nil
}

func removeNativeOwned(
	path string,
	expected os.FileInfo,
) error {
	current, err := os.Lstat(path)

	if os.IsNotExist(err) {
		return nil
	}

	if err != nil {
		return err
	}

	if !os.SameFile(expected, current) {
		return fmt.Errorf(
			"refusing to remove replaced path: %s",
			path,
		)
	}

	return os.Remove(path)
}

func (tx *nativeTransaction) createDir(
	path string,
	mode os.FileMode,
) error {
	if tx.closed {
		return fmt.Errorf("transaction closed")
	}

	if err := nativeSafeParent(path); err != nil {
		return err
	}

	if err := os.Mkdir(path, mode); err != nil {
		return err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf(
			"created directory requires inspection: %w",
			err,
		)
	}

	return tx.addUndo(path, func() error {
		return removeNativeOwned(path, info)
	})
}

func (tx *nativeTransaction) createFile(
	path string,
	data []byte,
	mode os.FileMode,
) error {
	if tx.closed {
		return fmt.Errorf("transaction closed")
	}

	if len(data) == 0 {
		return fmt.Errorf("empty installation file")
	}

	if err := nativeSafeParent(path); err != nil {
		return err
	}

	file, err := os.OpenFile(
		path,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		mode,
	)

	if err != nil {
		return err
	}

	info, err := file.Stat()

	if err != nil {
		return errors.Join(
			err,
			file.Close(),
		)
	}

	if err := tx.addUndo(path, func() error {
		return removeNativeOwned(path, info)
	}); err != nil {
		return errors.Join(err, file.Close())
	}

	n, writeErr := file.Write(data)

	if writeErr == nil && n != len(data) {
		writeErr = fmt.Errorf("short installation write")
	}

	var syncErr error

	if writeErr == nil {
		syncErr = file.Sync()
	}

	closeErr := file.Close()

	return errors.Join(
		writeErr,
		syncErr,
		closeErr,
	)
}

func nativeWithInstallLockInner(
	path string,
	work func() error,
) (result error) {
	if work == nil {
		return fmt.Errorf("missing installation work")
	}

	if err := nativeSafeParent(path); err != nil {
		return err
	}

	lock, err := os.OpenFile(
		path,
		os.O_CREATE|os.O_EXCL|os.O_WRONLY,
		0600,
	)

	if err != nil {
		return fmt.Errorf(
			"installation lock unavailable: %w",
			err,
		)
	}

	info, err := lock.Stat()
	if err != nil {
		return errors.Join(err, lock.Close())
	}

	defer func() {
		result = errors.Join(
			result,
			lock.Close(),
			removeNativeOwned(path, info),
		)
	}()

	if _, err := fmt.Fprintf(
		lock,
		"pid=%d\n",
		os.Getpid(),
	); err != nil {
		return err
	}

	if err := lock.Sync(); err != nil {
		return err
	}

	return work()
}

func nativeWithInstallLock(
	path string,
	work func() error,
) error {
	return controlNativeOperationGuard(
		path,
		func() error {
			return nativeWithInstallLockInner(path, work)
		},
	)
}
