package main

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type livePortMenuCall func(
	controlIPCRequest,
) (controlIPCResponse, error)

func livePortMenuInput(
	scanner *bufio.Scanner,
	out io.Writer,
	prompt string,
) (string, bool) {
	fmt.Fprint(out, prompt)

	if !scanner.Scan() {
		return "", false
	}

	return strings.TrimSpace(scanner.Text()), true
}

func livePortMenuPause(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	uiRule(out)
	fmt.Fprint(out, "Press ENTER to return to menu...")

	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			return
		}

		fmt.Fprint(out, "Press ENTER to return to menu...")
	}
}

func livePortMenuInventory(
	out io.Writer,
	call livePortMenuCall,
) (*managedPortInventory, bool) {
	response, err := call(controlIPCRequest{
		Version: 1,
		Action:  "ports-list",
	})

	if err != nil ||
		!response.OK ||
		!response.Connected ||
		!portMenuRole(response.Role) ||
		response.Inventory == nil {

		fmt.Fprintln(out,
			"Live control unavailable. No changes applied.")

		return nil, false
	}

	return response.Inventory, true
}

func livePortCompactInventory(
	out io.Writer,
	inventory managedPortInventory,
	localRole string,
	connected bool,
	synchronized bool,
) {
	if localRole == "" {
		localRole = "Unknown"
	}

	control := "DISCONNECTED"

	if connected {
		control = "CONNECTED"
	}

	fmt.Fprintf(out, "Local role      : %s\n",
		strings.ToUpper(localRole))

	fmt.Fprintf(out, "Control channel : %s\n",
		control)

	fmt.Fprintf(out, "Tunnel port     : %d\n",
		inventory.TunnelPort)

	fmt.Fprintf(out, "Total mappings  : %d\n",
		len(inventory.Rows))

	uiRule(out)

	fmt.Fprintf(out,
		"%-5s %-12s %-15s %-8s\n",
		"ID", "IRAN PORT", "FOREIGN PORT", "TYPE")

	uiRule(out)

	for i, row := range inventory.Rows {
		fmt.Fprintf(out,
			"%02d    %-12d %-15d %-8s\n",
			i+1,
			row.IranPort,
			row.ForeignPort,
			row.Protocol,
		)
	}

	uiRule(out)

	if synchronized {
		fmt.Fprintln(out,
			"Configuration: SYNCHRONIZED")
	} else {
		fmt.Fprintln(out,
			"Configuration: LOCAL ONLY")
	}

	fmt.Fprintln(out, "Traffic: NOT TESTED")
}

func livePortMenuConfirm(
	scanner *bufio.Scanner,
	out io.Writer,
	request livePortRequest,
) bool {
	uiRule(out)

	var prompt string

	switch request.Action {
	case "add":
		prompt = "Add this port? [y/N]: "
	case "edit":
		prompt = "Apply these changes? [y/N]: "
	case "remove":
		prompt = "Remove this port? [y/N]: "
	default:
		return false
	}

	for {
		answer, ok := livePortMenuInput(
			scanner, out, prompt,
		)

		if !ok {
			return false
		}

		switch strings.ToLower(answer) {
		case "y", "yes":
			return true
		case "", "n", "no":
			return false
		default:
			fmt.Fprintln(out,
				"Please enter y/yes or n/no.")
		}
	}
}

func livePortResultMatches(
	before managedPortInventory,
	after managedPortInventory,
	request livePortRequest,
) bool {
	expected := make(map[int]int)

	for _, row := range before.Rows {
		if _, exists := expected[row.ForeignPort]; exists {
			return false
		}

		expected[row.ForeignPort] = row.IranPort
	}

	switch request.Action {
	case "add":
		if _, exists := expected[request.NewPort]; exists {
			return false
		}

		expected[request.NewPort] = request.NewPort

	case "edit":
		public, exists := expected[request.OldPort]

		if !exists {
			return false
		}

		if _, exists := expected[request.NewPort]; exists {
			return false
		}

		delete(expected, request.OldPort)

		if public == request.OldPort {
			public = request.NewPort
		}

		expected[request.NewPort] = public

	case "remove":
		if _, exists := expected[request.OldPort]; !exists {
			return false
		}

		delete(expected, request.OldPort)

	default:
		return false
	}

	if before.TunnelPort != after.TunnelPort ||
		len(expected) != len(after.Rows) {
		return false
	}

	seen := make(map[int]bool)

	for _, row := range after.Rows {
		public, exists := expected[row.ForeignPort]

		if !exists ||
			seen[row.ForeignPort] ||
			public != row.IranPort {
			return false
		}

		seen[row.ForeignPort] = true
	}

	return true
}

func livePortMenuChange(
	scanner *bufio.Scanner,
	out io.Writer,
	call livePortMenuCall,
	action string,
) {
	uiHeading(out, strings.ToUpper(action)+" PORT")

	inventory, ok := livePortMenuInventory(out, call)

	if !ok {
		livePortMenuPause(scanner, out)
		return
	}

	request := livePortRequest{Action: action}

	if action == "remove" &&
		len(inventory.Rows) <= 1 {

		fmt.Fprintln(out, "Cannot remove the last port.")
		livePortMenuPause(scanner, out)
		return
	}

	if action == "edit" || action == "remove" {
		fmt.Fprintln(out, "Configured client ports:")

		for i, row := range inventory.Rows {
			fmt.Fprintf(out, "%02d. %d\n",
				i+1, row.ForeignPort)
		}

		value, ok := livePortMenuInput(
			scanner,
			out,
			"Select port (00 = Cancel): ",
		)

		if !ok || value == "0" || value == "00" {
			return
		}

		index, err := strconv.Atoi(value)

		if err != nil ||
			index < 1 ||
			index > len(inventory.Rows) {

			fmt.Fprintln(out, "Invalid selection.")
			livePortMenuPause(scanner, out)
			return
		}

		request.OldPort =
			inventory.Rows[index-1].ForeignPort
	}

	if action == "add" || action == "edit" {
		value, ok := livePortMenuInput(
			scanner,
			out,
			"New client port (00 = Cancel): ",
		)

		if !ok || value == "0" || value == "00" {
			return
		}

		port, err := strconv.Atoi(value)

		if err != nil || port < 1 || port > 65535 {
			fmt.Fprintln(out, "Invalid port.")
			livePortMenuPause(scanner, out)
			return
		}

		if port == inventory.TunnelPort {
			fmt.Fprintln(out, "Reserved tunnel port.")
			livePortMenuPause(scanner, out)
			return
		}

		for _, row := range inventory.Rows {
			if row.ForeignPort == port ||
				row.IranPort == port {

				fmt.Fprintln(out, "Port already configured.")
				livePortMenuPause(scanner, out)
				return
			}
		}

		request.NewPort = port
	}

	req := controlIPCRequest{
		Version: 1,
		Action:  "ports-change",
		Port:    &request,
	}

	if err := controlIPCValidate(req); err != nil {
		fmt.Fprintln(out, "Invalid request:", err)
		livePortMenuPause(scanner, out)
		return
	}

	uiRule(out)

	fmt.Fprintln(out, "Operation:",
		strings.ToUpper(action))

	if request.OldPort != 0 {
		fmt.Fprintln(out, "Current port:", request.OldPort)
	}

	if request.NewPort != 0 {
		fmt.Fprintln(out, "New port:", request.NewPort)
	}

	fmt.Fprintln(out, "Endpoints: Iran + Foreign")
	fmt.Fprintln(out, "Core may briefly restart.")

	if !livePortMenuConfirm(scanner, out, request) {
		fmt.Fprintln(out, "Operation cancelled.")
		return
	}

	clearMenuScreen(out)
	uiHeading(out, "PORT OPERATION RESULT")

	fmt.Fprintln(out, "Operation:",
		strings.ToUpper(action))

	if request.OldPort != 0 {
		fmt.Fprintln(out, "Previous port:", request.OldPort)
	}

	if request.NewPort != 0 {
		fmt.Fprintln(out, "New port:", request.NewPort)
	}

	uiRule(out)

	fmt.Fprintln(out, "Request validation: PASS")
	fmt.Fprintln(out, "Submitting coordinated transaction...")
	fmt.Fprintln(out, "Waiting for both endpoints...")

	started := time.Now()

	response, err := call(req)

	if err != nil ||
		!response.OK ||
		!portMenuRole(response.Role) {

		uiRule(out)

		fmt.Fprintln(out, "RESULT: NOT CONFIRMED")

		if err != nil {
			fmt.Fprintln(out, "Error:", err)
		} else if response.Error != "" {
			fmt.Fprintln(out, "Error:", response.Error)
		}

		fmt.Fprintln(out,
			"Rollback: NOT INDEPENDENTLY VERIFIED")

		fmt.Fprintln(out,
			"Check transaction status before retrying.")

		fmt.Fprintf(out, "Elapsed: %s\n",
			time.Since(started).Round(time.Millisecond))

		livePortMenuPause(scanner, out)
		return
	}

	fmt.Fprintln(out, "Transaction: COMMITTED")

	updated, verified := livePortMenuInventory(out, call)

	uiRule(out)

	if verified &&
		livePortResultMatches(*inventory, *updated, request) {

		fmt.Fprintln(out, "Iran port inventory: VERIFIED")
		fmt.Fprintln(out, "Foreign port inventory: VERIFIED")
		fmt.Fprintln(out, "Synchronization: VERIFIED")

		fmt.Fprintf(out, "Total mappings: %d -> %d\n",
			len(inventory.Rows), len(updated.Rows))

		uiRule(out)

		switch action {
		case "add":
			fmt.Fprintln(out, "PORT ADDED SUCCESSFULLY")

		case "edit":
			fmt.Fprintln(out, "PORT UPDATED SUCCESSFULLY")

		case "remove":
			fmt.Fprintln(out, "PORT REMOVED SUCCESSFULLY")
		}

	} else {
		fmt.Fprintln(out, "Transaction committed.")

		fmt.Fprintln(out,
			"Final inventory: NOT VERIFIED")

		fmt.Fprintln(out,
			"Refresh status before another operation.")
	}

	fmt.Fprintln(out, "Traffic: NOT TESTED")

	fmt.Fprintf(out, "Elapsed: %s\n",
		time.Since(started).Round(time.Millisecond))

	livePortMenuPause(scanner, out)
}
