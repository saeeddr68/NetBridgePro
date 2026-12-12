package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func linuxReleaseStoreLock(
	store string,
	work func() error,
) error {
	return withReleaseRecoveryLockLinux(
		store,
		func() error {
			legacy := filepath.Join(store, ".update.lock")

			if _, err := os.Lstat(legacy); err == nil {
				return fmt.Errorf(
					"legacy lock exists; inspection required",
				)
			} else if !os.IsNotExist(err) {
				return err
			}

			return work()
		},
	)
}

func init() {
	releaseStoreLockBackend = linuxReleaseStoreLock
}
