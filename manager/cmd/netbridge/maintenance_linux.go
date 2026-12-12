package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func init() {
	maintenanceBackup = func(parent string) (string, error) {
		if os.Geteuid() != 0 {
			return "", fmt.Errorf("root required")
		}
		if e := nativeTrustedDirectory(parent); e != nil {
			return "", e
		}
		if e := nativeTrustedDirectory(nativeConfigDir); e != nil {
			return "", e
		}
		for _, n := range roleFiles {
			if e := managedTrustedFile(filepath.Join(nativeConfigDir, n), false); e != nil {
				return "", e
			}
		}
		var dir string
		e := nativeWithInstallLock(nativeLinuxLayout().LockPath, func() error { var err error; dir, err = createConfigBackup(nativeConfigDir, parent); return err })
		return dir, e
	}
}
