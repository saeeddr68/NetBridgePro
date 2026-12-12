package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func guardPendingReleaseStages(store, current string) error {
	entries, err := os.ReadDir(store)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(store, entry.Name())
		if sameBundlePath(path, current) {
			continue
		}
		if !entry.IsDir() {
			if entry.Name() == ".recovery.lock" || entry.Name() == ".test-recovery.lock" || entry.Name() == ".update.lock" {
				continue
			}
			return fmt.Errorf("unexpected version store entry: %s", entry.Name())
		}
		if err := validateReleaseStore(path); err != nil {
			return err
		}
		data, err := readPrivateFile(filepath.Join(path, "journal.json"), 16384)
		if err != nil {
			return fmt.Errorf("unresolved stage %s: %w", entry.Name(), err)
		}
		j, err := decodeReleaseJournal(data)
		if err != nil {
			return err
		}
		if j.Stage != entry.Name() || (j.Phase != "committed" && j.Phase != "rolled-back") {
			return fmt.Errorf("pending release transaction: %s", entry.Name())
		}
	}
	return nil
}
