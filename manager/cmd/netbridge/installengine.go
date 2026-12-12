package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type nativeInstallLayout struct {
	ConfigDir string
	CorePath  string
	UnitPath  string
	LockPath  string
}

type nativeInstallRequest struct {
	TunnelName string
	Role       string
	Core       []byte
	SHA256     string
	Package    secureRolePackage
}

func (l nativeInstallLayout) validate() error {
	return l.validateWithCore(false)
}

func (l nativeInstallLayout) validateWithCore(reuse bool) error {
	paths := []string{
		l.ConfigDir,
		l.CorePath,
		l.UnitPath,
		l.LockPath,
	}

	seen := make(map[string]bool)

	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("absolute installation path required")
		}

		path = filepath.Clean(path)

		if seen[path] {
			return fmt.Errorf("duplicate installation path")
		}

		seen[path] = true

		if err := nativeSafeParent(path); err != nil {
			return err
		}

		if _, err := os.Lstat(path); err == nil {
			if !(reuse && path == l.CorePath) {
				return fmt.Errorf("installation path exists: %s", path)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	return nil
}

func installNativeFiles(
	r nativeInstallRequest,
	l nativeInstallLayout,
	verify func(string, string) error,
	activate func(*nativeTransaction) error,
) error {
	if verify == nil || activate == nil {
		return fmt.Errorf("installation callbacks required")
	}

	if r.TunnelName != "" {
		if err := validateTunnelName(r.TunnelName); err != nil {
			return err
		}
	}

	if r.Role != r.Package.Role {
		return fmt.Errorf("installation role mismatch")
	}

	if err := validateCoreDigest(
		r.Core, r.SHA256,
	); err != nil {
		return err
	}

	if err := validateRoleCertificates(
		r.Package, time.Now(),
	); err != nil {
		return err
	}

	config, err := renderNativeConfig(r.Package.Files["config.json"], r.Role, l)

	if err != nil {
		return err
	}

	defer clear(config)

	unit, err := renderNativeUnit(r.Role, l)
	if err != nil {
		return err
	}

	if err := l.validateWithCore(true); err != nil {
		return err
	}

	return nativeWithInstallLock(
		l.LockPath,
		func() error {
			reuse := false
			if _, err := os.Lstat(l.CorePath); err == nil {
				if err := checkReusableCore(l.CorePath, r.SHA256); err != nil {
					return err
				}
				reuse = true
			} else if !os.IsNotExist(err) {
				return err
			}
			return runNativeTransaction(
				func(tx *nativeTransaction) error {
					if err := tx.createDir(
						l.ConfigDir, 0700,
					); err != nil {
						return err
					}

					if r.TunnelName != "" {
						if err := tx.createFile(
							filepath.Join(l.ConfigDir, tunnelNameFile),
							[]byte(r.TunnelName),
							0600,
						); err != nil {
							return err
						}
					}

					for _, name := range roleFiles {
						data := r.Package.Files[name]

						if name == "config.json" {
							data = config
						}

						if err := tx.createFile(
							filepath.Join(l.ConfigDir, name),
							data, 0600,
						); err != nil {
							return err
						}
					}

					if !reuse {
						if err := tx.createFile(l.CorePath, r.Core, 0755); err != nil {
							return err
						}
					} else if err := checkReusableCore(l.CorePath, r.SHA256); err != nil {
						return err
					}

					if err := verify(
						l.CorePath,
						filepath.Join(l.ConfigDir, "config.json"),
					); err != nil {
						return err
					}

					if err := tx.createFile(
						l.UnitPath, unit, 0644,
					); err != nil {
						return err
					}

					return activate(tx)
				},
			)
		},
	)
}
