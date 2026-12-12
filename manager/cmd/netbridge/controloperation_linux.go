package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const controlOperationDir = "/var/lib/netbridge-operation"

func controlOperationAcquire() (func(), error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("root required")
	}

	if err := controlServiceDirectory(
		controlOperationDir,
	); err != nil {
		return nil, err
	}

	return controlAcquireProcessLock(controlOperationDir)
}

func controlOperationPending(root string) error {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}

	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe control state directory")
	}

	decision := filepath.Join(
		root, "coordinator", "decision.json",
	)

	if _, err := os.Lstat(decision); err == nil {
		return errors.New("pending control decision")
	} else if !os.IsNotExist(err) {
		return err
	}

	dir := filepath.Join(root, "participant")

	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}

		path := filepath.Join(dir, entry.Name())

		data, err := controlConfigRead(path, 16384)
		if err != nil {
			return err
		}

		if _, err := controlConfigObject(data); err != nil {
			return err
		}

		var state controlParticipantState

		if err := json.Unmarshal(data, &state); err != nil {
			return err
		}

		if !controlJournalIDPattern.MatchString(state.ID) ||
			entry.Name() != state.ID+".json" {
			return errors.New("invalid transaction state")
		}

		switch state.Phase {
		case "committed", "rolled_back":
		default:
			return errors.New("pending control transaction")
		}
	}

	return nil
}

func controlOperationExternal(
	work func() error,
) error {
	release, err := controlOperationAcquire()
	if err != nil {
		return err
	}
	defer release()

	if err := controlOperationPending(
		controlServiceState,
	); err != nil {
		return err
	}

	return work()
}

func init() {
	controlNativeOperationGuard = func(
		path string,
		work func() error,
	) error {
		if path != nativeLinuxLayout().LockPath {
			return work()
		}

		return controlOperationExternal(work)
	}

	controlParticipantOperationGuard = func(
		dir string,
		work func() error,
	) error {
		expected := filepath.Join(
			controlServiceState, "participant",
		)

		if dir != expected {
			return work()
		}

		release, err := controlOperationAcquire()
		if err != nil {
			return err
		}
		defer release()

		if _, err := os.Lstat(
			nativeLinuxLayout().LockPath,
		); err == nil {
			return errors.New("native operation lock exists")
		} else if !os.IsNotExist(err) {
			return err
		}

		return work()
	}
}
