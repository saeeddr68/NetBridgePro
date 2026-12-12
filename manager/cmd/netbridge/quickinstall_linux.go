//go:build linux

package main

import (
	"fmt"
	"os"
)

func init() {
	quickPlatformCheck = func() error {
		if os.Geteuid() != 0 {
			return fmt.Errorf("root privileges required")
		}

		return nativeTrustedDirectory("/var/lib")
	}

	quickWorkspace = func() (string, error) {
		if err := quickPlatformCheck(); err != nil {
			return "", err
		}

		return os.MkdirTemp(
			"/var/lib", "netbridge-setup.",
		)
	}
}
