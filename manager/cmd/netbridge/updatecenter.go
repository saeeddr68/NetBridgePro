package main

import (
	"bufio"
	"fmt"
	"io"
)

type updateCenterAction string

const (
	updateCoreOnline     updateCenterAction = "core-online"
	updateCoreOffline    updateCenterAction = "core-offline"
	updateManagerOnline  updateCenterAction = "manager-online"
	updateManagerOffline updateCenterAction = "manager-offline"
)

type updateCenterBackend struct {
	Versions func(io.Writer) error
	Prepare  func(updateCenterAction, *bufio.Scanner, io.Writer) error
	Rollback func(*bufio.Scanner, io.Writer) error
}

var nativeUpdateCenterBackend = updateCenterBackend{}

func updateCenterMenu(
	scanner *bufio.Scanner,
	out io.Writer,
	backend updateCenterBackend,
) {
	actions := map[string]updateCenterAction{
		"01": updateCoreOnline,
		"02": updateCoreOffline,
		"03": updateManagerOnline,
		"04": updateManagerOffline,
	}

	for {
		fmt.Fprintln(out, "\n========== SMART UPDATE CENTER ==========")
		fmt.Fprintln(out, "Independent signed component updates. Core update may interrupt traffic.")
		fmt.Fprintln(out, "01. Update Core Online")
		fmt.Fprintln(out, "02. Update Core Offline")
		fmt.Fprintln(out, "03. Update Manager Online")
		fmt.Fprintln(out, "04. Update Manager Offline")
		fmt.Fprintln(out, "05. Installed Versions")
		fmt.Fprintln(out, "06. Recover interrupted update")
		fmt.Fprintln(out, "00. Back")
		fmt.Fprint(out, "Select an option: ")

		if !scanner.Scan() {
			return
		}

		choice := normalize(scanner.Text())

		if len(choice) == 1 {
			choice = "0" + choice
		}

		if action, ok := actions[choice]; ok {
			if backend.Prepare == nil {
				fmt.Fprintln(out, "Update installation is disabled.")
				fmt.Fprintln(out, "Trusted release key and recovery backend are required.")
				continue
			}

			if err := backend.Prepare(action, scanner, out); err != nil {
				fmt.Fprintf(out, "Update failed: %v\n", err)
			}
			continue
		}

		switch choice {
		case "00":
			return

		case "05":
			if backend.Versions == nil {
				fmt.Fprintln(out, "Installed version inspection requires Linux.")
				continue
			}
			if err := backend.Versions(out); err != nil {
				fmt.Fprintf(out, "Version inspection failed: %v\n", err)
			}

		case "06":
			if backend.Rollback == nil {
				fmt.Fprintln(out, "Automatic rollback is not enabled.")
				continue
			}
			if err := backend.Rollback(scanner, out); err != nil {
				fmt.Fprintf(out, "Rollback failed: %v\n", err)
			}

		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}

func secureUpdateCenter(scanner *bufio.Scanner, out io.Writer) {
	updateCenterMenu(scanner, out, nativeUpdateCenterBackend)
}
