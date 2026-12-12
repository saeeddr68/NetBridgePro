package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func replaceTunnelNameFile(path, name string) error {
	if err := validateTunnelName(name); err != nil {
		return err
	}

	if err := nativeSafeParent(path); err != nil {
		return err
	}

	if err := nativeTrustedDirectory(filepath.Dir(path)); err != nil {
		return err
	}

	if _, err := os.Lstat(path); err == nil {
		if err := managedTrustedFile(path, false); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()

	file, err := os.CreateTemp(
		filepath.Dir(path), ".tunnel-name-*",
	)
	if err != nil {
		return err
	}

	temporary := file.Name()
	defer os.Remove(temporary)
	defer file.Close()

	if err := file.Chmod(0600); err != nil {
		return err
	}

	n, err := file.WriteString(name)
	if err != nil {
		return err
	}
	if n != len(name) {
		return fmt.Errorf("short metadata write")
	}

	if err := file.Sync(); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	staged, err := readPrivateFile(temporary, 128)
	if err != nil {
		return err
	}

	if string(staged) != name {
		return fmt.Errorf("staged name verification failed")
	}

	if err := os.Rename(temporary, path); err != nil {
		return err
	}

	if err := directory.Sync(); err != nil {
		return fmt.Errorf(
			"name replaced but durability unverified: %w", err,
		)
	}

	installed, err := readPrivateFile(path, 128)
	if err != nil {
		return err
	}

	if string(installed) != name {
		return fmt.Errorf("installed name verification failed")
	}

	return nil
}

func renameNativeTunnel(name string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root privileges required")
	}

	if err := validateTunnelName(name); err != nil {
		return err
	}

	layout := nativeLinuxLayout()

	return nativeWithInstallLock(layout.LockPath, func() error {
		if err := managedLinuxGuard(runCommand); err != nil {
			return err
		}

		config := filepath.Join(layout.ConfigDir, "config.json")

		if err := managedTrustedFile(config, false); err != nil {
			return err
		}

		data, err := readPrivateFile(config, 1048576)
		if err != nil {
			return err
		}
		defer clear(data)

		if decodeTunnelRole(data) == "" {
			return fmt.Errorf("unrecognized tunnel role")
		}

		return replaceTunnelNameFile(
			filepath.Join(layout.ConfigDir, tunnelNameFile),
			name,
		)
	})
}

func init() {
	renameInstalledTunnel = renameNativeTunnel
}
