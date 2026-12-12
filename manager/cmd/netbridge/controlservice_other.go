//go:build !linux

package main

import (
	"fmt"
	"os"
)

func runControlServiceCommand(_ []string) int {
	fmt.Fprintln(
		os.Stderr,
		"control-service requires Linux",
	)

	return 2
}
