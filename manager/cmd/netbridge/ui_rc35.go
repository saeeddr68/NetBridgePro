package main

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

var rc35MainReturn bool

func uiRule(out io.Writer) { fmt.Fprintln(out, strings.Repeat("=", 48)) }
func rc35Status(out io.Writer, run commandRunner) {
	uiHeading(out, "TUNNEL STATUS")
	units := discoverUnits(run)
	if len(units) == 0 {
		fmt.Fprintln(out, "[INFO] No loaded tunnel detected; discovery may be unavailable.")
		return
	}
	for _, unit := range units {
		data, err := run("systemctl", "show", unit, "-p", "ActiveState", "-p", "SubState", "-p", "MainPID", "-p", "NRestarts", "-p", "MemoryCurrent", "-p", "MemoryPeak", "-p", "TasksCurrent", "-p", "UnitFileState", "-p", "CPUUsageNSec", "-p", "ActiveEnterTimestamp")
		if err != nil {
			fmt.Fprintln(out, "[FAIL] Service status unavailable")
			continue
		}
		m := map[string]string{}
		for _, line := range strings.Split(data, "\n") {
			k, v, ok := strings.Cut(line, "=")
			if ok {
				m[k] = v
			}
		}
		value := func(k string) string {
			if m[k] == "" {
				return "Unavailable"
			}
			return m[k]
		}
		pid, _ := strconv.Atoi(m["MainPID"])
		if m["ActiveState"] == "active" && m["SubState"] == "running" && pid > 0 {
			fmt.Fprintln(out, "[PASS] ACTIVE - service running")
		} else {
			fmt.Fprintln(out, "[INFO] Service state:", value("ActiveState"))
		}
		if unit == nativeServiceName {
			showInstalledTunnelIdentity(out)
		}
		serverRow(out, "Service", unit)
		serverRow(out, "Auto start", value("UnitFileState"))
		if m["UnitFileState"] == "disabled" {
			fmt.Fprintln(out, "[INFO] Automatic boot start disabled")
		}
		serverRow(out, "PID", value("MainPID"))
		serverRow(out, "Restarts", value("NRestarts"))
		uiRule(out)
		fmt.Fprintln(out, "RESOURCE USAGE")
		for _, k := range []string{"MemoryCurrent", "MemoryPeak"} {
			v, e := strconv.ParseUint(m[k], 10, 64)
			if e == nil && v != ^uint64(0) {
				serverRow(out, map[string]string{"MemoryCurrent": "Memory Usage", "MemoryPeak": "Peak Memory"}[k], fmt.Sprintf("%.2f MiB", float64(v)/1048576))
			} else {
				serverRow(out, map[string]string{"MemoryCurrent": "Memory Usage", "MemoryPeak": "Peak Memory"}[k], "Unavailable")
			}
		}
		serverRow(out, "Tasks", value("TasksCurrent"))
		if cpu, err := strconv.ParseUint(
			m["CPUUsageNSec"], 10, 64,
		); err == nil && cpu != ^uint64(0) {
			serverRow(
				out, "CPU time",
				fmt.Sprintf("%.2f s", float64(cpu)/1e9),
			)
		} else {
			serverRow(out, "CPU time", "Unavailable")
		}
		showTelemetryResources(out, run, unit)
		uiRule(out)
	}
	showCoreTelemetry(out, run, false)
}
func rc35StatusMenu(s *bufio.Scanner, out io.Writer, run commandRunner) {
	for {
		clearMenuScreen(out)
		rc35Status(out, run)
		uiRule(out)
		fmt.Fprintln(out, "01. Refresh Status\n02. Live Monitoring\n03. Test Tunnel Health\n00. Back to Main Menu")
		uiRule(out)
		fmt.Fprint(out, "Select an option: ")
		if !s.Scan() {
			return
		}
		switch releaseMenuChoice(s.Text()) {
		case "00":
			return
		case "02":
			liveCoreTelemetry(out, run, s)
		case "03":
			clearMenuScreen(out)
			uiHeading(out, "TUNNEL HEALTH TEST")
			testCoreTelemetryHealth(out, run)
			fmt.Fprint(out, "Press ENTER to return: ")
			if !s.Scan() {
				return
			}
		case "01":
		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}
