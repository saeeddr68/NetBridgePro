package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

func rc363SelectTestPort(
	s *bufio.Scanner,
	out io.Writer,
	rows []managedPortRow,
) (int, bool) {
	for {
		fmt.Fprint(out, "Select a port: ")

		if !s.Scan() {
			return -1, false
		}

		value := strings.TrimSpace(s.Text())

		// Preserve the legacy empty-input behavior.
		if value == "" {
			continue
		}

		if value == "00" || value == "0" {
			return -1, false
		}

		number, err := strconv.Atoi(value)

		if err == nil &&
			number > 0 &&
			number <= 65535 {

			// Explicit short menu index.
			if len(value) <= 2 &&
				number <= len(rows) {
				return number - 1, true
			}

			match := -1
			ambiguous := false

			for i, row := range rows {
				if row.ForeignPort == number {
					if match != -1 {
						ambiguous = true
						break
					}

					match = i
				}
			}

			if match >= 0 && !ambiguous {
				return match, true
			}

			if !ambiguous &&
				number <= len(rows) {
				return number - 1, true
			}
		}

		fmt.Fprintln(out,
			"Invalid port selection. Please try again.")

	}
}

func rc363TestPorts(
	s *bufio.Scanner,
	out io.Writer,
	read portInventoryReader,
) {
	for {
		clearMenuScreen(out)
		uiHeading(out, "TEST PORTS")

		if read == nil {
			fmt.Fprintln(out, "Inventory unavailable.")
			livePortMenuPause(s, out)
			return
		}

		inv, err := read()

		if err != nil {
			fmt.Fprintln(out,
				"Unable to read ports:", err)

			livePortMenuPause(s, out)
			return
		}

		serverRow(out, "Tunnel role",
			displayInstalledRole(inv.Role))

		serverRow(out, "Tunnel port",
			strconv.Itoa(inv.TunnelPort))

		serverRow(out, "Configured ports",
			strconv.Itoa(len(inv.Rows)))

		uiRule(out)

		fmt.Fprintln(out, "01. Test All Ports")

		fmt.Fprintln(out, "02. Test Single Port")

		fmt.Fprintln(out, "00. Back")

		uiRule(out)

		var choice string

		for {
			fmt.Fprint(out, "Select an option: ")

			if !s.Scan() {
				return
			}

			raw := strings.TrimSpace(s.Text())

			// Empty Enter must not display an error.
			if raw == "" {
				continue
			}

			choice = releaseMenuChoice(raw)

			if choice == "00" ||
				choice == "01" ||
				choice == "02" {
				break
			}

			fmt.Fprintln(out,
				"Invalid option. Please try again.")

		}

		if choice == "00" {
			return
		}

		if len(inv.Rows) == 0 {
			fmt.Fprintln(out, "No configured ports.")
			livePortMenuPause(s, out)
			continue
		}

		rows := inv.Rows

		if choice == "02" {
			clearMenuScreen(out)
			uiHeading(out, "TEST SINGLE PORT")

			serverRow(out, "Tunnel role",
				displayInstalledRole(inv.Role))

			uiRule(out)

			for i, row := range rows {
				fmt.Fprintf(out,
					"%02d. Client port %d\n",
					i+1, row.ForeignPort)
			}

			fmt.Fprintln(out, "00. Back")

			uiRule(out)

			fmt.Fprintln(out,
				"Enter a list number or configured port.")

			index, selected := rc363SelectTestPort(
				s, out, rows,
			)

			if !selected {
				if s.Err() != nil {
					return
				}

				continue
			}

			rows = rows[index : index+1]
		}

		clearMenuScreen(out)
		uiHeading(out, "PORT TEST RESULTS")

		serverRow(out, "Tunnel role",
			displayInstalledRole(inv.Role))

		serverRow(out, "Selected ports",
			strconv.Itoa(len(rows)))

		started := time.Now()
		passed := 0

		for _, row := range rows {
			uiRule(out)

			serverRow(out, "Client port",
				strconv.Itoa(row.ForeignPort))

			addr := row.TargetAddress

			if inv.Role == "Server" {
				addr = row.ListenAddress

				host, port, err :=
					net.SplitHostPort(addr)

				if err != nil {
					fmt.Fprintln(out,
						"[FAIL] Invalid listener")
					continue
				}

				switch host {
				case "", "0.0.0.0":
					host = "127.0.0.1"
				case "::":
					host = "::1"
				}

				addr = net.JoinHostPort(host, port)

				serverRow(out, "Test scope",
					"Local public listener")

			} else if inv.Role == "Client" {
				serverRow(out, "Test scope",
					"Local target service")

			} else {
				fmt.Fprintln(out,
					"[FAIL] Unknown local role")
				continue
			}

			serverRow(out, "Endpoint", addr)

			conn, err := net.DialTimeout(
				"tcp", addr, 2*time.Second,
			)

			if err != nil {
				fmt.Fprintf(out,
					"[FAIL] TCP connect: %v\n", err)

				continue
			}

			_ = conn.Close()
			passed++

			fmt.Fprintln(out,
				"[PASS] Local TCP connect")
		}

		uiRule(out)

		fmt.Fprintln(out, "TEST SUMMARY")

		fmt.Fprintf(out,
			"TCP checks passed: %d/%d\n",
			passed, len(rows))

		fmt.Fprintf(out,
			"TCP checks failed: %d/%d\n",
			len(rows)-passed, len(rows))

		fmt.Fprintf(out, "Elapsed: %s\n",
			time.Since(started).Round(time.Millisecond))

		if passed == len(rows) {
			fmt.Fprintln(out,
				"[PASS] All selected local TCP checks passed.")
		} else {
			fmt.Fprintln(out,
				"[FAIL] One or more local TCP checks failed.")
		}

		fmt.Fprintln(out,
			"[INFO] Listener ownership: NOT VERIFIED")

		fmt.Fprintln(out,
			"[INFO] Remote tunnel path: NOT VERIFIED")

		fmt.Fprintln(out,
			"[INFO] Application traffic: NOT VERIFIED")

		livePortMenuPause(s, out)
	}
}
