package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type managementBackend struct {
	status    func() (quickServiceHealth, error)
	action    func(tunnelAction) (quickServiceHealth, error)
	logs      func() (string, error)
	smartLogs func(*bufio.Scanner, io.Writer)
	details   func(io.Writer)
}

var nativeManagementBackend = func() (managementBackend, error) {
	return managementBackend{},
		fmt.Errorf("tunnel management requires Linux")
}

func managementState(h quickServiceHealth) string {
	if managedRunning(h) {
		return "Running"
	}

	if managedStopped(h) {
		return "Stopped"
	}

	if h.ActiveState == "failed" {
		return "Failed"
	}

	return h.ActiveState
}

func managementBootState(h quickServiceHealth) string {
	switch h.UnitFileState {
	case "enabled":
		return "Enabled"
	case "disabled":
		return "Disabled"
	default:
		return h.UnitFileState
	}
}

func printManagementStatus(
	out io.Writer,
	backend managementBackend,
) {
	h, err := backend.status()

	if err != nil {
		fmt.Fprintln(out, "Service status unavailable:", err)
		return
	}

	if managedRunning(h) {
		fmt.Fprintln(out, "[PASS] Service: Running")
	} else {
		fmt.Fprintln(out, "Service:", managementState(h))
	}
	if h.UnitFileState == "disabled" {
		fmt.Fprintln(out, "[INFO] Auto Start: Disabled")
	} else {
		fmt.Fprintln(out, "Auto Start:", managementBootState(h))
	}
	fmt.Fprintln(out, "PID:", h.MainPID)
	fmt.Fprintln(out, "Restarts:", h.NRestarts)
}

func managementMenu(
	scanner *bufio.Scanner,
	out io.Writer,
	backend managementBackend,
) {
	if backend.status == nil ||
		backend.action == nil ||
		backend.logs == nil {
		fmt.Fprintln(out, "Management backend unavailable.")
		return
	}

	actions := map[string]tunnelAction{
		"01": tunnelStart,
		"02": tunnelStop,
		"03": tunnelRestart,
		"04": tunnelEnable,
		"05": tunnelDisable,
	}

	message := ""
	for {
		clearMenuScreen(out)
		uiHeading(out, "MANAGE TUNNEL")
		showInstalledTunnelIdentity(out)
		if message != "" {
			fmt.Fprintln(out, message)
			message = ""
		}

		printManagementStatus(out, backend)
		if backend.details != nil {
			backend.details(out)
		}

		uiRule(out)
		fmt.Fprintln(out, "01. Start Tunnel")
		fmt.Fprintln(out, "02. Stop Tunnel")
		fmt.Fprintln(out, "03. Restart Tunnel")
		fmt.Fprintln(out, "04. Enable Auto Start")
		fmt.Fprintln(out, "05. Disable Auto Start")
		fmt.Fprintln(out, "06. Smart Log Viewer")
		fmt.Fprintln(out, "07. Refresh Status")
		fmt.Fprintln(out, "00. Back")
		uiRule(out)
		fmt.Fprint(out, "Select an option: ")

		if !scanner.Scan() {
			return
		}

		choice := normalize(scanner.Text())
		if choice == "" {
			continue
		}

		if len(choice) == 1 {
			choice = "0" + choice
		}

		switch choice {
		case "00":
			return

		case "07":
			clearMenuScreen(out)
			continue

		case "06":
			if backend.smartLogs != nil {
				backend.smartLogs(scanner, out)
				continue
			}
			logs, err := backend.logs()

			if err != nil {
				fmt.Fprintln(out, "Unable to read logs:", err)
			} else {
				fmt.Fprintln(out, logs)
			}

			if _, terminal := out.(oceanWriter); terminal {
				fmt.Fprint(out, "Press ENTER to return: ")
				if !scanner.Scan() {
					return
				}
			}
			continue
		}

		action, ok := actions[choice]

		if !ok {
			message = "Invalid option."
			continue
		}

		if action == tunnelStop ||
			action == tunnelRestart {
			fmt.Fprintln(
				out,
				"Warning: connected users may be disconnected.",
			)
		}

		confirmation := strings.ToUpper(string(action))

		fmt.Fprintf(
			out,
			"Type %s to continue: ",
			confirmation,
		)

		if !scanner.Scan() {
			return
		}

		if !strings.EqualFold(strings.TrimSpace(scanner.Text()), confirmation) {
			message = "Operation cancelled."
			continue
		}

		_, err := backend.action(action)
		if err != nil {
			message = fmt.Sprint("Operation not verified: ", err)
			continue
		}
		message = "[PASS] Operation completed successfully.\n[WAIT] End-to-end connectivity: not verified"
	}
}

func secureManagementMenu(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	backend, err := nativeManagementBackend()

	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(out, "No tunnel installed. Use Install Tunnel first.")
		} else {
			fmt.Fprintln(out, "Management unavailable:", err)
		}
		return
	}

	managementMenu(scanner, out, backend)
}
