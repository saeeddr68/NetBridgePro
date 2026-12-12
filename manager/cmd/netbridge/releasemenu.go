package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type releaseMenuEntry struct {
	Number string
	Label  string
	Legacy string
}

var releaseMenuEntries = []releaseMenuEntry{
	{"01", "Install Tunnel", "Install Tunnel"},
	{"02", "Manage Tunnel", "Manage Tunnels"},
	{"03", "Manage Ports", ""},
	{"04", "Tunnel Status", "Service Status"},
	{"05", "Server Information", "Server Information"},
	{"06", "Network Optimization", "Network Optimization"},
	{"07", "Connection Test", "Connection Tester"},
	{"08", "Smart Update Center", ""},

	{"09", "Advanced Settings", "Advanced Settings"},
	{"10", "Uninstall Center", "Uninstall"},
	{"00", "Exit", ""},
}

func releaseMenuChoice(value string) string {
	value = normalize(value)

	if len(value) == 1 &&
		value[0] >= '0' && value[0] <= '9' {
		return "0" + value
	}

	return value
}

func releaseMenuLookup(
	value string,
) (releaseMenuEntry, bool) {
	choice := releaseMenuChoice(value)

	for _, entry := range releaseMenuEntries {
		if entry.Number == choice {
			return entry, true
		}
	}

	return releaseMenuEntry{}, false
}

func printReleaseMenu(out io.Writer) {
	var rendered strings.Builder

	printReleaseMenuOriginal(&rendered)

	fmt.Fprint(out,
		menuUXSpaceMain(rendered.String()))
}

func printReleaseMenuOriginal(out io.Writer) {
	fmt.Fprintln(out, "================================================")
	fmt.Fprintln(out, "              NETBRIDGE PRO")
	fmt.Fprintln(out, "                 "+version)
	fmt.Fprintln(out, "          DEVELOPMENT PREVIEW")
	fmt.Fprintln(out, "          BUILD: "+version)
	fmt.Fprintln(out, "================================================")

	for _, entry := range releaseMenuEntries {
		fmt.Fprintf(
			out, "%s  %s\n",
			entry.Number, entry.Label,
		)
	}

	uiRule(out)
	fmt.Fprint(out, "Select an option: ")
}

func releaseUpdateMenu(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	for {
		fmt.Fprintln(out, "\n========== UPDATE ==========")
		fmt.Fprintln(out, "01. Update Core")
		fmt.Fprintln(out, "02. Update Manager")
		fmt.Fprintln(out, "00. Back")
		fmt.Fprint(out, "Select an option: ")

		if !scanner.Scan() {
			return
		}

		switch releaseMenuChoice(scanner.Text()) {
		case "00":
			return

		case "01":
			fmt.Fprintln(
				out,
				"Core update is not available in this preview.",
			)

		case "02":
			fmt.Fprintln(
				out,
				"Manager update is not available in this preview.",
			)

		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}

func releasePortsMenu(
	scanner *bufio.Scanner,
	out io.Writer,
	read portInventoryReader,
) {
	for {
		clearMenuScreen(out)
		uiHeading(out, "PORT MANAGEMENT")

		status, statusErr := releaseLivePortCall(
			controlIPCRequest{
				Version: 1,
				Action:  "status",
			},
		)

		connected := statusErr == nil &&
			status.OK && status.Connected

		localRole := ""

		if statusErr == nil && status.OK {
			localRole = status.Role
		}

		displayed := false

		if connected && portMenuRole(status.Role) {
			response, err := releaseLivePortCall(
				controlIPCRequest{
					Version: 1,
					Action:  "ports-list",
				},
			)

			if err == nil &&
				response.OK &&
				response.Connected &&
				response.Role == status.Role &&
				response.Inventory != nil {

				livePortCompactInventory(
					out,
					*response.Inventory,
					localRole,
					true,
					true,
				)

				displayed = true
			}
		}

		if !displayed && read != nil {
			inventory, err := read()

			if err == nil {
				if localRole == "" {
					localRole = inventory.Role
				}

				livePortCompactInventory(
					out,
					inventory,
					localRole,
					connected,
					false,
				)

				displayed = true

			} else if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(out, "No tunnel installed.")

			} else {
				fmt.Fprintln(out, "Unable to read ports:", err)
			}
		}

		if !displayed {
			fmt.Fprintln(out, "Port inventory unavailable.")
		}

		if !connected || !portMenuRole(localRole) {
			fmt.Fprintln(out,
				"Port changes require connected peer control.")
		}

		uiRule(out)

		fmt.Fprintln(out, "01. Add Port")
		fmt.Fprintln(out, "02. Edit Port")
		fmt.Fprintln(out, "03. Remove Port")
		fmt.Fprintln(out, "04. Test Ports")
		fmt.Fprintln(out, "05. Refresh Status")
		fmt.Fprintln(out, "00. Back")

		uiRule(out)
		fmt.Fprint(out, "Select an option: ")

		if !scanner.Scan() {
			return
		}

		choice := releaseMenuChoice(scanner.Text())

		switch choice {
		case "00":
			return

		case "01", "02", "03":
			clearMenuScreen(out)

			action := map[string]string{
				"01": "add",
				"02": "edit",
				"03": "remove",
			}[choice]

			livePortMenuChange(
				scanner,
				out,
				releaseLivePortCall,
				action,
			)

		case "04":
			clearMenuScreen(out)
			rc363TestPorts(scanner, out, read)

		case "05":
			continue

		default:
			fmt.Fprintln(out, "Invalid option.")
			livePortMenuPause(scanner, out)
		}
	}
}

type releaseLegacyDispatch func(
	string, *bufio.Scanner, io.Writer,
)

func runReleaseMenu(
	in io.Reader,
	out io.Writer,
	dispatch releaseLegacyDispatch,
	read portInventoryReader,
) int {
	scanner := bufio.NewScanner(in)

	for {
		clearMenuScreen(out)
		printReleaseMenu(out)

		if !scanner.Scan() {
			if scanner.Err() != nil {
				return 1
			}

			return 0
		}

		choice := releaseMenuChoice(scanner.Text())

		if choice == "exit" || choice == "q" {
			return 0
		}

		entry, exists := releaseMenuLookup(choice)

		if !exists {
			fmt.Fprintln(out, "Invalid option.")
			continue
		}

		switch entry.Number {
		case "00":
			return 0

		case "03":
			clearMenuScreen(out)
			releasePortsMenu(scanner, out, read)

		case "08":
			clearMenuScreen(out)
			secureUpdateCenter(scanner, out)

		default:
			if dispatch == nil {
				fmt.Fprintln(out, "Operation unavailable.")
				continue
			}

			for {
				clearMenuScreen(out)
				if entry.Legacy != "Manage Tunnels" && entry.Legacy != "Install Tunnel" && entry.Legacy != "Service Status" && entry.Legacy != "Advanced Settings" && entry.Legacy != "Uninstall" {
					fmt.Fprintf(out, "========== %s ==========\n", entry.Label)
				}
				dispatch(entry.Legacy, scanner, out)
				if rc35Exit {
					return 0
				}
				if entry.Legacy == "Uninstall" || entry.Legacy == "Install Tunnel" || entry.Legacy == "Service Status" || entry.Legacy == "Manage Tunnels" || entry.Legacy == "Advanced Settings" {
					rc35MainReturn = false
					break
				}
				if !sectionAgain(scanner, out) {
					break
				}
			}
		}
	}
}

var releaseLivePortCall livePortMenuCall = nativeLivePortMenuCall
