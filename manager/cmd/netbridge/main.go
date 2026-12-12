package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

const version = "v.1.0.1"

var options = []string{
	"Install Tunnel",
	"Manage Tunnels",
	"Service Status",
	"Server Information",
	"Network Optimization",
	"Connection Tester",
	"Update Core",
	"Update Manager",

	"Advanced Settings",
	"Uninstall",
}

func normalize(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '\u06F0' && r <= '\u06F9':
			return '0' + (r - '\u06F0')
		case r >= '\u0660' && r <= '\u0669':
			return '0' + (r - '\u0660')
		default:
			return r
		}
	}, strings.TrimSpace(value))
}

func runMenu(in io.Reader, out io.Writer) int {
	scanner := bufio.NewScanner(in)

	for {
		fmt.Fprintln(out, strings.Repeat("=", 48))
		fmt.Fprintln(out, "              NETBRIDGE PRO")
		fmt.Fprintln(out, "                 "+version)
		fmt.Fprintln(out, "          DEVELOPMENT PREVIEW")
		fmt.Fprintln(out, strings.Repeat("=", 48))

		for i, option := range options {
			fmt.Fprintf(out, "%02d  %s\n", i+1, option)
		}

		fmt.Fprintln(out, "00  Exit")
		fmt.Fprint(out, "Select an option: ")

		if !scanner.Scan() {
			if scanner.Err() != nil {
				return 1
			}
			return 0
		}

		choice := strings.ToLower(normalize(scanner.Text()))

		if choice == "0" || choice == "00" ||
			choice == "exit" || choice == "q" {
			return 0
		}

		valid := false

		for i, option := range options {
			if choice == fmt.Sprintf("%02d", i+1) ||
				choice == fmt.Sprintf("%d", i+1) {
				fmt.Fprintln(out, option)
				dispatch(option, scanner, out)
				valid = true
				break
			}
		}

		if !valid {
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "control-ipc" {
		os.Exit(runControlIPCCommand(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "control-service" {
		os.Exit(runControlServiceCommand(os.Args[2:]))
	}

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "pairing-worker":
			if err := runPairingWorker(os.Args[2:]); err != nil {
				os.Exit(1)
			}
			return
		case "version", "--version", "-v":
			fmt.Println("NetBridge Manager", version)
			return
		case "menu":
			if len(os.Args) != 2 {
				os.Exit(2)
			}
		default:
			fmt.Fprintln(os.Stderr, "Unknown command")
			os.Exit(2)
		}
	}

	os.Exit(runReleaseMenu(os.Stdin, oceanTerminal(os.Stdout), dispatch, nativePortInventory))
}
