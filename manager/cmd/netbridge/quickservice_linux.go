//go:build linux

package main

import (
	"fmt"
	"io"
)

func init() {
	quickFinalize = func(out io.Writer) {
		if err := quickPlatformCheck(); err != nil {
			fmt.Fprintln(out, "Final verification:", err)
			return
		}

		reportQuickFinalization(out, runCommand)
	}
}
