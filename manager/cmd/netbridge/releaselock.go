package main

import (
	"fmt"
	"path/filepath"
)

var releaseStoreLockBackend = func(
	store string,
	work func() error,
) error {
	return nativeWithInstallLock(
		filepath.Join(store, ".update.lock"),
		work,
	)
}

func withReleaseStoreLock(
	store string,
	work func() error,
) error {
	if work == nil {
		return fmt.Errorf("missing release operation")
	}

	if err := validateReleaseStore(store); err != nil {
		return err
	}

	return releaseStoreLockBackend(store, work)
}
