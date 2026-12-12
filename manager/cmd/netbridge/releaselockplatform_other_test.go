//go:build !linux

package main

import (
	"fmt"
	"os"
)

func verifyTestRecoveryLockPlatform(
	info os.FileInfo,
) error {
	return fmt.Errorf("unexpected persistent lock")
}
