//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func nativeTrustedDirectory(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("absolute trusted path required")
	}

	for {
		info, err := os.Lstat(path)

		if err != nil {
			return err
		}

		if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return fmt.Errorf("unsafe directory: %s", path)
		}

		stat, ok := info.Sys().(*syscall.Stat_t)

		if !ok || stat.Uid != 0 {
			return fmt.Errorf("directory not root-owned: %s", path)
		}

		parent := filepath.Dir(path)

		if parent == path {
			return nil
		}

		path = parent
	}
}

func init() { reusableCoreGuard = func(path string) error { return managedTrustedFile(path, true) } }

func nativeLinuxLayout() nativeInstallLayout {
	return nativeInstallLayout{
		ConfigDir: nativeConfigDir,
		CorePath:  nativeCorePath,
		UnitPath:  "/etc/systemd/system/netbridge.service",
		LockPath:  "/etc/.netbridge-install.lock",
	}
}

func nativeLinuxInstall(r nativeInstallRequest) error {
	return nativeLinuxInstallAt(
		r, nativeLinuxLayout(), nativeServiceName,
	)
}

func nativeLinuxInstallAt(
	r nativeInstallRequest,
	layout nativeInstallLayout,
	serviceName string,
) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root privileges required")
	}

	if serviceName != nativeServiceName {
		if !strings.HasPrefix(serviceName, "netbridge-lab-") ||
			!strings.HasSuffix(serviceName, ".service") {
			return fmt.Errorf("invalid laboratory service name")
		}

		for _, c := range serviceName {
			if !strings.ContainsRune(
				"abcdefghijklmnopqrstuvwxyz0123456789-.",
				c,
			) {
				return fmt.Errorf("invalid service name")
			}
		}

		expected := filepath.Join(
			"/run/systemd/system", serviceName,
		)

		if layout.UnitPath != expected {
			return fmt.Errorf("invalid laboratory unit path")
		}

		for _, path := range []string{
			layout.ConfigDir,
			layout.CorePath,
			layout.LockPath,
		} {
			if !strings.HasPrefix(
				filepath.Clean(path),
				"/var/lib/netbridge-v1-install.",
			) {
				return fmt.Errorf("path outside laboratory")
			}
		}
	} else if layout != nativeLinuxLayout() {
		return fmt.Errorf("invalid production layout")
	}

	for _, path := range []string{
		layout.ConfigDir,
		layout.CorePath,
		layout.UnitPath,
		layout.LockPath,
	} {
		if err := nativeTrustedDirectory(
			filepath.Dir(path),
		); err != nil {
			return err
		}
	}

	const systemctl = "/usr/bin/systemctl"

	state, err := runCommand(
		systemctl,
		"show",
		serviceName,
		"--property=LoadState",
		"--value",
	)

	if err != nil {
		return fmt.Errorf("systemd inspection failed: %w", err)
	}

	if strings.TrimSpace(state) != "not-found" {
		return fmt.Errorf("existing service detected")
	}

	verify := func(core, config string) error {
		output, err := runCommand(
			core,
			"validate-mvp",
			"--config",
			config,
		)

		if err != nil {
			return fmt.Errorf(
				"core validation failed: %w: %s",
				err, output,
			)
		}

		return nil
	}

	activate := func(tx *nativeTransaction) error {
		if serviceName == nativeServiceName {
			if err := tx.createFile(filepath.Join(layout.ConfigDir, rc36ManifestName), []byte(rc36Manifest), 0600); err != nil {
				return err
			}
		}
		if serviceName == nativeServiceName {
			if err := rc3621InstallJournal(tx); err != nil {
				return err
			}
		}
		// Preserve installed files if service shutdown cannot
		// be confirmed during rollback.
		preserveFiles := false

		for i := range tx.undo {
			original := tx.undo[i].run

			tx.undo[i].run = func() error {
				if preserveFiles {
					return fmt.Errorf(
						"installation retained: service shutdown unconfirmed",
					)
				}

				return original()
			}
		}
		// Registered before any systemd state change.
		// File rollback follows in reverse order.
		if err := tx.addUndo(
			"systemd cleanup",
			func() error {
				_, stopErr := runCommand(
					systemctl, "stop", serviceName,
				)

				if stopErr != nil {
					preserveFiles = true
					return fmt.Errorf(
						"service stop requires inspection: %w",
						stopErr,
					)
				}

				state, stateErr := runCommand(
					systemctl, "show", serviceName,
					"-p", "ActiveState",
					"-p", "MainPID",
				)

				stopped := false
				zeroPID := false

				for _, line := range strings.Split(state, "\n") {
					switch strings.TrimSpace(line) {
					case "ActiveState=inactive", "ActiveState=failed":
						stopped = true
					case "MainPID=0":
						zeroPID = true
					}
				}

				if stateErr != nil || !stopped || !zeroPID {
					preserveFiles = true
					return fmt.Errorf(
						"service shutdown could not be confirmed",
					)
				}

				if serviceName == nativeServiceName {
					if _, err := runCommand(systemctl, "disable", serviceName); err != nil {
						preserveFiles = true
						return fmt.Errorf("boot activation rollback failed: %w", err)
					}
				}
				_, resetErr := runCommand(
					systemctl, "reset-failed", serviceName,
				)

				// A successfully stopped service may not be failed.
				_ = resetErr

				return nil
			},
		); err != nil {
			return err
		}

		if output, err := runCommand(
			systemctl, "daemon-reload",
		); err != nil {
			return fmt.Errorf(
				"daemon reload failed: %w: %s",
				err, output,
			)
		}

		if output, err := runCommand(
			systemctl, "start", serviceName,
		); err != nil {
			return fmt.Errorf(
				"service start failed: %w: %s",
				err, output,
			)
		}

		var initialPID string

		for i := 0; i < 5; i++ {
			time.Sleep(time.Second)

			output, err := runCommand(
				systemctl,
				"show",
				serviceName,
				"-p", "ActiveState",
				"-p", "SubState",
				"-p", "MainPID",
				"-p", "NRestarts",
			)

			if err != nil {
				return err
			}

			fields := make(map[string]string)

			for _, line := range strings.Split(output, "\n") {
				key, value, ok := strings.Cut(line, "=")

				if ok {
					fields[key] = strings.TrimSpace(value)
				}
			}

			pid, err := strconv.Atoi(fields["MainPID"])

			if err != nil ||
				pid <= 0 ||
				fields["ActiveState"] != "active" ||
				fields["SubState"] != "running" ||
				fields["NRestarts"] != "0" {
				return fmt.Errorf("service health check failed")
			}

			if i == 0 {
				initialPID = fields["MainPID"]
			} else if initialPID != fields["MainPID"] {
				return fmt.Errorf("service PID changed")
			}
		}

		if serviceName == nativeServiceName {
			if _, err := enableQuickAutoStart(runCommand); err != nil {
				return err
			}
		}
		return nil
	}

	err = installNativeFiles(
		r, layout, verify, activate,
	)

	if err != nil {
		_, reloadErr := runCommand(
			systemctl, "daemon-reload",
		)

		return errors.Join(err, reloadErr)
	}

	return nil
}
