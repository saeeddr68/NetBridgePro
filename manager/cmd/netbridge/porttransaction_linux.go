//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func replacePortConfigLinux(
	source, destination string,
) error {
	if filepath.Dir(source) != filepath.Dir(destination) {
		return fmt.Errorf(
			"configuration replacement requires same directory",
		)
	}

	if err := nativeSafeParent(source); err != nil {
		return err
	}

	if err := nativeSafeParent(destination); err != nil {
		return err
	}

	if err := managedTrustedFile(
		source, false,
	); err != nil {
		return err
	}

	if err := managedTrustedFile(
		destination, false,
	); err != nil {
		return err
	}

	return os.Rename(source, destination)
}
