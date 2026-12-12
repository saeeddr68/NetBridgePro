package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

var universalScan = func(out io.Writer) error {
	return fmt.Errorf("Linux required")
}

var universalRemove = func(out io.Writer) error {
	return fmt.Errorf("Linux required")
}

func universalUninstallMenu(
	s *bufio.Scanner,
	out io.Writer,
	scanOnly bool,
) bool {
	uiHeading(out, "ALL VERSIONS INVENTORY")

	if err := universalScan(out); err != nil {
		fmt.Fprintln(out, "[FAIL]", err)
		return false
	}

	if scanOnly {
		fmt.Fprintln(out, "[PASS] Read-only scan completed")
		return false
	}

	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "WARNING: Active tunnels will disconnect.")
	fmt.Fprintln(out, "A private recovery archive will be created.")
	fmt.Fprintln(out, "Close all other NetBridge sessions.")
	fmt.Fprintln(out, "Unknown files and recovery backups are retained.")
	fmt.Fprintln(out, "Confirm that customer downtime is authorized.")
	for {
		fmt.Fprint(out, "Do you want to continue with uninstall? [Yes/No]: ")

		if !s.Scan() {
			fmt.Fprintln(out, "Cancelled. No changes.")
			return false
		}

		answer := strings.ToLower(strings.TrimSpace(s.Text()))

		if answer == "" || answer == "n" || answer == "no" {
			fmt.Fprintln(out, "Cancelled. No changes.")
			return false
		}

		if answer == "y" || answer == "yes" {
			break
		}

		fmt.Fprintln(out, "Please enter Yes or No.")
	}

	if err := universalRemove(out); err != nil {
		fmt.Fprintln(out, "[FAIL] Cleanup incomplete:", err)
		fmt.Fprintln(out, "[INFO] Inspect recovery archive.")
		return false
	}

	fmt.Fprintln(out, "[PASS] Verified legacy cleanup completed.")
	fmt.Fprintln(out, "[INFO] Retained Native and unknown artifacts require further validation.")
	return true
}
