package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	cyan   = "\033[96m"
	green  = "\033[92m"
	yellow = "\033[93m"
	red    = "\033[91m"
	bold   = "\033[1m"
	reset  = "\033[0m"
)

var menuItems = []string{
	"System Information",
	"Service Status",
	"Installation Wizard",
	"Tunnel Management",
	"Secure Pairing",
	"Traffic Monitor",
	"Bandwidth Control",
	"Backup & Restore",
	"Update Manager",
	"Diagnostics",
}

func paint(c, value string, enabled bool) string {
	if !enabled {
		return value
	}
	return c + value + reset
}

func render(out io.Writer, version string, color bool) {
	border := strings.Repeat("=", 48)

	fmt.Fprintln(out)
	fmt.Fprintln(out, paint(cyan, border, color))
	fmt.Fprintln(out, paint(bold+cyan,
		"               NETBRIDGE PRO", color))
	fmt.Fprintln(out, "             MANAGEMENT CONSOLE")
	fmt.Fprintln(out, paint(cyan, border, color))
	fmt.Fprintln(out, " Version:", version)
	fmt.Fprintf(out, " Platform: %s / %s\n",
		runtime.GOOS, runtime.GOARCH)
	fmt.Fprintln(out, strings.Repeat("-", 48))

	for i, item := range menuItems {
		suffix := ""
		if i >= 3 {
			suffix = paint(yellow, " [Planned]", color)
		}

		fmt.Fprintf(out, "  %s  %s%s\n",
			paint(cyan, fmt.Sprintf("%02d", i+1), color),
			item, suffix)
	}

	fmt.Fprintln(out, strings.Repeat("-", 48))
	fmt.Fprintln(out, paint(red, "  00  Exit", color))
	fmt.Fprintln(out, paint(cyan, border, color))
	fmt.Fprint(out, paint(green, " Select an option: ", color))
}

func systemInfo(out io.Writer) {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "Unknown"
	}

	fmt.Fprintln(out, "\n=== SYSTEM INFORMATION ===")
	fmt.Fprintln(out, "Hostname:", hostname)
	fmt.Fprintln(out, "OS:", runtime.GOOS)
	fmt.Fprintln(out, "Architecture:", runtime.GOARCH)
	fmt.Fprintln(out, "Logical CPUs:", runtime.NumCPU())
	fmt.Fprintln(out, "Go runtime:", runtime.Version())
	fmt.Fprintln(out, "Local time:", time.Now().Format(time.RFC3339))
}

func serviceStatus(out io.Writer) {
	fmt.Fprintln(out, "\n=== SERVICE STATUS ===")

	if runtime.GOOS != "linux" {
		fmt.Fprintln(out, "systemd status is available on Linux.")
		return
	}

	path, err := exec.LookPath("systemctl")
	if err != nil {
		fmt.Fprintln(out, "systemctl not available.")
		return
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second)
	defer cancel()

	result, err := exec.CommandContext(
		ctx, path,
		"list-units", "--all",
		"--type=service", "--no-pager",
		"--no-legend", "netbridge*.service",
	).CombinedOutput()

	if err != nil {
		fmt.Fprintln(out, "Unable to query systemd:", err)
		return
	}

	if strings.TrimSpace(string(result)) == "" {
		fmt.Fprintln(out, "No matching loaded NetBridge services.")
		return
	}

	fmt.Fprintln(out, strings.TrimSpace(string(result)))
}

func Run(in io.Reader, out io.Writer, version string, color bool) int {
	scanner := bufio.NewScanner(in)

	for {
		render(out, version, color)

		if !scanner.Scan() {
			if scanner.Err() != nil {
				fmt.Fprintln(out, "Input error:", scanner.Err())
				return 1
			}
			return 0
		}

		choice := strings.ToLower(strings.TrimSpace(scanner.Text()))

		switch choice {
		case "0", "00", "q", "exit":
			fmt.Fprintln(out, paint(green, "Goodbye.", color))
			return 0

		case "1", "01":
			systemInfo(out)

		case "2", "02":
			serviceStatus(out)

		case "3", "03":
			installationWizard(scanner, out, color, in)

		case "4", "04", "5", "05",
			"6", "06", "7", "07", "8", "08",
			"9", "09", "10":
			fmt.Fprintln(out, paint(yellow,
				"Coming soon: not implemented in this build.", color))

		default:
			fmt.Fprintln(out, paint(red,
				"Invalid option. Please try again.", color))
			continue
		}

		fmt.Fprint(out, "\nPress Enter to return to menu...")

		if !scanner.Scan() {
			if scanner.Err() != nil {
				return 1
			}
			return 0
		}
	}
}
