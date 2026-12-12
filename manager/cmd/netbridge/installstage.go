package main

import (
	"fmt"
	"os"
	"path/filepath"
)

type nativeStageRequest struct {
	Role        string
	PackagePath string
	KeyPath     string
	Destination string
}

func (r nativeStageRequest) validate() error {
	if _, err := runtimeRole(r.Role); err != nil {
		return err
	}

	for _, path := range []string{
		r.PackagePath,
		r.KeyPath,
		r.Destination,
	} {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("absolute path required")
		}
	}

	if err := separatedBundlePaths(
		filepath.Dir(r.PackagePath),
		filepath.Dir(r.KeyPath),
	); err != nil {
		return err
	}

	if err := checkPrivateDir(
		filepath.Dir(r.Destination),
	); err != nil {
		return err
	}

	if err := nativeSafeParent(
		r.Destination,
	); err != nil {
		return err
	}

	if _, err := os.Lstat(r.Destination); err == nil {
		return fmt.Errorf("destination already exists")
	} else if !os.IsNotExist(err) {
		return err
	}

	return nil
}

func loadNativeStagePackage(
	r nativeStageRequest,
) (secureRolePackage, error) {
	var empty secureRolePackage

	if err := r.validate(); err != nil {
		return empty, err
	}

	for _, path := range []string{
		r.PackagePath,
		r.KeyPath,
	} {
		if err := checkPrivateDir(
			filepath.Dir(path),
		); err != nil {
			return empty, err
		}

		if err := nativeSafeParent(path); err != nil {
			return empty, err
		}
	}

	key, err := readPrivateFile(r.KeyPath, 32)
	if err != nil {
		return empty, err
	}
	defer clear(key)

	if len(key) != 32 {
		return empty, fmt.Errorf("invalid key size")
	}

	encrypted, err := readPrivateFile(
		r.PackagePath,
		maxPackageSize,
	)
	if err != nil {
		return empty, err
	}

	return openRolePackage(
		encrypted,
		key,
		r.Role,
	)
}

func stageNativeInstallation(
	r nativeStageRequest,
) error {
	p, err := loadNativeStagePackage(r)
	if err != nil {
		return err
	}
	defer clearRoleFiles(p)

	config, err := prepareNativeConfig(
		p.Files["config.json"],
		r.Role,
	)
	if err != nil {
		return err
	}
	defer clear(config)

	unit, err := nativeUnit(r.Role)
	if err != nil {
		return err
	}

	lockPath := filepath.Join(
		filepath.Dir(r.Destination),
		".netbridge-stage.lock",
	)

	return nativeWithInstallLock(
		lockPath,
		func() error {
			return runNativeTransaction(
				func(tx *nativeTransaction) error {
					if err := tx.createDir(
						r.Destination,
						0700,
					); err != nil {
						return err
					}

					configDir := filepath.Join(
						r.Destination,
						"config",
					)

					if err := tx.createDir(
						configDir,
						0700,
					); err != nil {
						return err
					}

					for _, name := range roleFiles {
						data := p.Files[name]

						if name == "config.json" {
							data = config
						}

						if err := tx.createFile(
							filepath.Join(configDir, name),
							data,
							0600,
						); err != nil {
							return err
						}
					}

					if err := tx.createFile(
						filepath.Join(
							r.Destination,
							nativeServiceName,
						),
						unit,
						0600,
					); err != nil {
						return err
					}

					return tx.createFile(
						filepath.Join(
							r.Destination,
							"STAGING-ONLY.txt",
						),
						[]byte(
							"Not installed.\n"+
								"Certificate and core verification "+
								"required before activation.\n",
						),
						0600,
					)
				},
			)
		},
	)
}
