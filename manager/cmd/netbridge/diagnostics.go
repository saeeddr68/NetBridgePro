package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type commandRunner func(
	string, ...string,
) (string, error)

func runCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	data, err := exec.CommandContext(
		ctx, name, args...,
	).CombinedOutput()

	if ctx.Err() != nil {
		return string(data), ctx.Err()
	}

	return string(data), err
}

var knownUnits = []string{
	"netbridge.service",
	"netbridge-production.service",
}

func discoverUnits(run commandRunner) []string {
	var found []string

	for _, unit := range knownUnits {
		output, err := run(
			"systemctl", "show", unit,
			"--property=LoadState", "--value",
		)

		if err == nil &&
			strings.TrimSpace(output) == "loaded" {
			found = append(found, unit)
		}
	}

	return found
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()

	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func printCommand(
	out io.Writer,
	run commandRunner,
	name string,
	args ...string,
) {
	data, err := run(name, args...)

	if data != "" {
		fmt.Fprintln(out, strings.TrimSpace(data))
	}

	if err != nil {
		fmt.Fprintf(out, "Unavailable: %v\n", err)
	}
}

func showCore(out io.Writer) {
	paths := []string{
		"/usr/local/bin/netbridge-core",
		"/usr/local/bin/netbridge-production",
	}

	found := false

	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		found = true

		fmt.Fprintf(out, "Core path: %s\n", path)
		fmt.Fprintf(out, "Size: %.2f MiB\n",
			float64(info.Size())/1048576)

		hash, err := fileDigest(path)
		if err != nil {
			fmt.Fprintf(out, "Hash error: %v\n", err)
			continue
		}

		fmt.Fprintln(out, "SHA256:", hash)
	}

	if !found {
		fmt.Fprintln(out, "No installed core detected.")
	}
}

func showService(out io.Writer, run commandRunner) {
	units := discoverUnits(run)

	if len(units) == 0 {
		fmt.Fprintln(out, "No tunnel installed. Use Install Tunnel first.")
		return
	}

	for _, unit := range units {
		fmt.Fprintln(out, "\nService:", unit)

		printCommand(
			out, run, "systemctl", "show", unit,
			"-p", "ActiveState",
			"-p", "SubState",
			"-p", "MainPID",
			"-p", "NRestarts",
			"-p", "MemoryCurrent",
			"-p", "MemoryPeak",
			"-p", "TasksCurrent",
			"-p", "UnitFileState",
		)
	}
}

func showServer(out io.Writer, run commandRunner) {
	hostname, _ := os.Hostname()

	showInstalledTunnelIdentity(out)
	serverRow(out, "Hostname", hostname)
	serverRow(out, "Architecture", runtime.GOARCH)
	serverRow(out, "Logical CPUs", fmt.Sprint(runtime.NumCPU()))

	serverRow(out, "Kernel", commandValue(run, "uname", "-sr"))
	serverRow(out, "Uptime", commandValue(run, "uptime", "-p"))
	fmt.Fprintln(out, "\n========== RESOURCE USAGE ==========")
	cpu, ok := sampleCPU(run)
	if ok {
		resourceRow(out, "CPU", "", cpu, 100)
	} else {
		serverRow(out, "CPU", "Unavailable")
	}
	data, err := run("free", "-m")
	if err == nil {
		for _, line := range strings.Split(data, "\n") {
			f := strings.Fields(line)
			if len(f) >= 3 && (f[0] == "Mem:" || f[0] == "Swap:") {
				label := "RAM"
				if f[0] == "Swap:" {
					label = "Swap"
				}
				used, _ := strconv.ParseFloat(f[2], 64)
				total, _ := strconv.ParseFloat(f[1], 64)
				resourceRow(out, label, f[2]+" / "+f[1]+" MiB", used, total)
			}
		}
	} else {
		serverRow(out, "Memory", "Unavailable")
	}
	data, err = run("df", "-hP", "/")
	if err == nil {
		lines := strings.Split(strings.TrimSpace(data), "\n")
		f := strings.Fields(lines[len(lines)-1])
		if len(f) >= 6 {
			pct, e := strconv.ParseFloat(strings.TrimSuffix(f[4], "%"), 64)
			if e == nil {
				resourceRow(out, "Disk /", f[2]+" / "+f[1], pct, 100)
			}
		}
	} else {
		serverRow(out, "Disk", "Unavailable")
	}
	fmt.Fprintln(out, "\n========== NETWORK ==========")
	data, err = run("ip", "-brief", "address")
	if err != nil {
		serverRow(out, "Interfaces", "Unavailable")
		return
	}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		serverRow(out, f[0], f[1])
		for _, addr := range f[2:] {
			label := "IPv4"
			if strings.Contains(addr, ":") {
				label = "IPv6"
			}
			serverRow(out, label, addr)
		}
	}
}

func selectUnit(
	scanner *bufio.Scanner,
	out io.Writer,
	units []string,
) string {
	if len(units) == 0 {
		fmt.Fprintln(out, "No tunnel installed. Use Install Tunnel first.")
		return ""
	}

	for i, unit := range units {
		fmt.Fprintf(out, "%d. %s\n", i+1, unit)
	}

	fmt.Fprintln(out, "0. Back")
	fmt.Fprint(out, "Select service: ")

	if !scanner.Scan() {
		return ""
	}

	choice := normalize(scanner.Text())

	for i, unit := range units {
		if choice == fmt.Sprint(i+1) {
			return unit
		}
	}

	return ""
}

func manageService(
	scanner *bufio.Scanner,
	out io.Writer,
	run commandRunner,
) {
	unit := selectUnit(
		scanner, out, discoverUnits(run),
	)

	if unit == "" {
		return
	}

	fmt.Fprintln(out, "01. Start")
	fmt.Fprintln(out, "02. Stop")
	fmt.Fprintln(out, "03. Restart")
	fmt.Fprintln(out, "00. Back")
	fmt.Fprint(out, "Select action: ")

	if !scanner.Scan() {
		return
	}

	var action string

	switch normalize(scanner.Text()) {
	case "1", "01":
		action = "start"
	case "2", "02":
		action = "stop"
	case "3", "03":
		action = "restart"
	default:
		return
	}

	fmt.Fprintln(out, "Service:", unit)
	fmt.Fprintln(out, "Action:", action)
	fmt.Fprintln(out, "This may interrupt active tunnels.")

	confirmation := strings.ToUpper(action)

	fmt.Fprintf(out, "Type %s to confirm: ", confirmation)

	if !scanner.Scan() ||
		strings.TrimSpace(scanner.Text()) != confirmation {
		fmt.Fprintln(out, "Cancelled.")
		return
	}

	data, err := run("systemctl", action, unit)

	if data != "" {
		fmt.Fprintln(out, data)
	}

	if err != nil {
		fmt.Fprintln(out, "Operation failed:", err)
		return
	}

	fmt.Fprintln(out, "Command completed.")
	showService(out, run)
}

func showLayout(out io.Writer) {
	for _, dir := range []string{
		"/etc/netbridge",
		"/etc/netbridge-production",
		"/var/lib/netbridge",
	} {
		info, err := os.Stat(dir)

		if err == nil && info.IsDir() {
			fmt.Fprintln(out, "Detected:", filepath.Clean(dir))
		}
	}
}

func dispatch(
	option string,
	scanner *bufio.Scanner,
	out io.Writer,
) {
	if option == "Install Tunnel" {
		installationMenu(scanner, out)
		return
	}
	switch option {
	case "Backup & Restore", "Uninstall", "Network Optimization", "Connection Tester", "Manage Tunnels",
		"Service Status",
		"Server Information",
		"Advanced Settings":

		if runtime.GOOS != "linux" {
			fmt.Fprintln(out, "Linux server required.")
			return
		}

	default:
		fmt.Fprintln(out, "Not implemented yet.")
		return
	}

	switch option {
	case "Backup & Restore":
		maintenanceMenu(scanner, out)
	case "Uninstall":
		rc34UninstallMenu(scanner, out)
	case "Network Optimization":
		networkInspection(out, runCommand)
	case "Connection Tester":
		connectionTestMenu(scanner, out)
	case "Manage Tunnels":
		secureManagementMenu(scanner, out)

	case "Service Status":
		rc35StatusMenu(scanner, out, runCommand)

	case "Server Information":
		showServer(out, runCommand)

	case "Advanced Settings":
		advancedTunnelSettings(scanner, out)
	}
}
