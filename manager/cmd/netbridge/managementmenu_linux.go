//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func managedTrustedFile(
	path string,
	executable bool,
) error {
	if err := nativeTrustedDirectory(
		filepath.Dir(path),
	); err != nil {
		return err
	}

	info, err := os.Lstat(path)

	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() {
		return fmt.Errorf(
			"unsafe file type: %s", path,
		)
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	if !ok ||
		stat.Uid != 0 ||
		info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf(
			"unsafe file ownership or permissions: %s",
			path,
		)
	}

	if executable &&
		info.Mode().Perm()&0100 == 0 {
		return fmt.Errorf(
			"core is not executable",
		)
	}

	return nil
}

func managedLinuxGuard(
	run commandRunner,
) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root access required")
	}

	layout := nativeLinuxLayout()

	if err := managedTrustedFile(
		layout.UnitPath, false,
	); err != nil {
		return err
	}

	if err := managedTrustedFile(
		layout.CorePath, true,
	); err != nil {
		return err
	}

	if err := nativeTrustedDirectory(
		layout.ConfigDir,
	); err != nil {
		return err
	}

	output, err := run(
		"/usr/bin/systemctl",
		"show",
		nativeServiceName,
		"-p", "FragmentPath",
		"--value",
	)

	if err != nil {
		return err
	}

	if strings.TrimSpace(output) != layout.UnitPath {
		return fmt.Errorf(
			"unexpected service unit location",
		)
	}

	output, err = run(
		"/usr/bin/systemctl",
		"show",
		nativeServiceName,
		"-p", "DropInPaths",
		"--value",
	)

	if err != nil {
		return err
	}

	if strings.TrimSpace(output) != "" {
		return fmt.Errorf(
			"custom service overrides require manual review",
		)
	}

	return nil
}

func managedLinuxAction(
	action tunnelAction,
) (quickServiceHealth, error) {
	var health quickServiceHealth

	if !managedActionValid(action) {
		return health, fmt.Errorf(
			"unsupported management action",
		)
	}

	if err := managedLinuxGuard(runCommand); err != nil {
		return health, err
	}

	layout := nativeLinuxLayout()

	err := nativeWithInstallLock(
		layout.LockPath,
		func() error {
			if err := managedLinuxGuard(
				runCommand,
			); err != nil {
				return err
			}

			var actionErr error

			health, actionErr = executeManagedAction(
				action,
				runCommand,
				time.Sleep,
			)

			if actionErr != nil {
				return actionErr
			}

			if action == tunnelStart ||
				action == tunnelRestart {
				for sample := 0; sample < 3; sample++ {
					time.Sleep(time.Second)

					next, err := readQuickServiceHealth(
						runCommand,
					)

					if err != nil {
						return err
					}

					if !managedRunning(next) ||
						next.MainPID != health.MainPID ||
						next.NRestarts != health.NRestarts {
						return fmt.Errorf(
							"service did not remain stable",
						)
					}

					health = next
				}
			}

			return nil
		},
	)

	return health, err
}

func init() {
	nativeManagementBackend = func() (
		managementBackend, error,
	) {
		if err := managedLinuxGuard(
			runCommand,
		); err != nil {
			return managementBackend{}, err
		}

		return managementBackend{
			status: func() (
				quickServiceHealth, error,
			) {
				if err := managedLinuxGuard(
					runCommand,
				); err != nil {
					return quickServiceHealth{}, err
				}

				return readQuickServiceHealth(
					runCommand,
				)
			},

			action:    managedLinuxAction,
			smartLogs: rc3621LogMenu,
			details:   func(out io.Writer) { rc3621Details(out) },

			logs: func() (string, error) {
				if err := managedLinuxGuard(
					runCommand,
				); err != nil {
					return "", err
				}

				return runCommand(
					"/usr/bin/journalctl",
					"-u", nativeServiceName,
					"-n", "50",
					"--no-pager",
					"-o", "short-iso",
				)
			},
		}, nil
	}
}
