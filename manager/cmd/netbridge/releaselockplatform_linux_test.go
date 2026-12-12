package main

import (
	"fmt"
	"os"
	"syscall"
)

func verifyTestRecoveryLockPlatform(
	info os.FileInfo,
) error {
	stat, ok := info.Sys().(*syscall.Stat_t)

	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("invalid lock owner")
	}

	if stat.Nlink != 1 {
		return fmt.Errorf("invalid lock link count")
	}

	return nil
}
