//go:build linux

package main

import (
	"fmt"
	"path/filepath"
)

func readNativePortInventory() (
	managedPortInventory, error,
) {
	var result managedPortInventory

	if err := managedLinuxGuard(runCommand); err != nil {
		return result, err
	}

	layout := nativeLinuxLayout()

	configPath := filepath.Join(
		layout.ConfigDir, "config.json",
	)

	if err := managedTrustedFile(
		configPath, false,
	); err != nil {
		return result, err
	}

	err := nativeWithInstallLock(
		layout.LockPath,
		func() error {
			if err := managedLinuxGuard(
				runCommand,
			); err != nil {
				return err
			}

			if err := managedTrustedFile(
				configPath, false,
			); err != nil {
				return err
			}

			data, err := readPrivateFile(
				configPath, managedMaxConfigSize,
			)

			if err != nil {
				return err
			}

			defer clear(data)

			if _, err := runCommand(
				layout.CorePath,
				"validate-mvp",
				"--config",
				configPath,
			); err != nil {
				return fmt.Errorf(
					"core configuration validation failed: %w",
					err,
				)
			}

			result, err = parseManagedPorts(data)

			return err
		},
	)

	return result, err
}

func init() {
	nativePortInventory = readNativePortInventory
}
