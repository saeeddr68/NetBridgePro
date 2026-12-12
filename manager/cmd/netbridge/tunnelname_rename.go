package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

var renameInstalledTunnel = func(string) error {
	return fmt.Errorf("Linux server required")
}

func renameTunnelMenu(s *bufio.Scanner, out io.Writer) {
	clearMenuScreen(out)
	uiHeading(out, "RENAME TUNNEL")

	role := installedTunnelRole()

	if role == "" {
		fmt.Fprintln(out, "[WARN] No recognized tunnel installed.")
		return
	}

	current := installedTunnelName()
	serverRow(out, "Tunnel role", formatTunnelRole(role, current))

	if current == "" {
		serverRow(out, "Current name", "Not assigned")
	} else {
		serverRow(out, "Current name", current)
	}

	for {
		fmt.Fprint(out, "New tunnel name (Enter to cancel): ")

		if !s.Scan() {
			return
		}

		name := strings.TrimSpace(s.Text())

		if name == "" {
			fmt.Fprintln(out, "Cancelled. No files changed.")
			return
		}

		if err := validateTunnelName(name); err != nil {
			fmt.Fprintln(out, "[WARN]", err)
			continue
		}

		if name == current {
			fmt.Fprintln(out, "[INFO] Tunnel name unchanged.")
			return
		}

		serverRow(out, "New identity", formatTunnelRole(role, name))
		fmt.Fprint(out, "Confirm rename [y/N]: ")

		if !s.Scan() {
			return
		}

		answer := strings.TrimSpace(s.Text())

		if !strings.EqualFold(answer, "y") &&
			!strings.EqualFold(answer, "yes") {
			fmt.Fprintln(out, "Cancelled. No files changed.")
			return
		}

		if err := renameInstalledTunnel(name); err != nil {
			fmt.Fprintln(out, "[FAIL] Rename not verified:", err)
			return
		}

		fmt.Fprintln(out, "[PASS] Tunnel name updated.")
		serverRow(out, "Tunnel role", formatTunnelRole(role, name))
		fmt.Fprintln(out, "[INFO] No service restart requested.")
		return
	}
}

func advancedTunnelSettings(s *bufio.Scanner, out io.Writer) {
	for {
		clearMenuScreen(out)
		uiHeading(out, "ADVANCED SETTINGS")
		showInstalledTunnelIdentity(out)

		name := installedTunnelName()
		if name == "" {
			name = "Not assigned"
		}

		serverRow(out, "Tunnel name", name)

		uiRule(out)
		fmt.Fprintln(out, "01. Rename Tunnel")
		fmt.Fprintln(out, "02. Component Information")
		fmt.Fprintln(out, "00. Back")
		uiRule(out)
		fmt.Fprint(out, "Select an option: ")

		if !s.Scan() {
			return
		}

		switch releaseMenuChoice(s.Text()) {
		case "00":
			return

		case "01":
			renameTunnelMenu(s, out)

		case "02":
			clearMenuScreen(out)
			uiHeading(out, "COMPONENT INFORMATION")
			fmt.Fprintln(out, "Manager version:", version)
			showCore(out)
			showLayout(out)

		default:
			fmt.Fprintln(out, "Invalid option.")
		}

		fmt.Fprint(out, "Press ENTER to return: ")

		if !s.Scan() {
			return
		}
	}
}
