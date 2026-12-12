package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"
)

var rc34Uninstall = func(io.Writer, bool) error { return fmt.Errorf("Linux required") }
var rc35Exit bool

func rc34UninstallMenu(s *bufio.Scanner, out io.Writer) {
	for {
		uiHeading(out, "UNINSTALL CENTER")
		showInstalledTunnelIdentity(out)
		fmt.Fprintln(out, "01. Uninstall Tunnel Only\n02. Complete Uninstall\n00. Back")
		fmt.Fprint(out, "Select an option: ")
		if !s.Scan() {
			return
		}
		choice := releaseMenuChoice(s.Text())

		if choice == "00" {
			return
		}
		if choice != "01" && choice != "02" {
			fmt.Fprintln(out, "Invalid option.")
			continue
		}
		complete := choice == "02"
		if err := uninstallPreview(out, complete); err != nil {
			fmt.Fprintln(out, "[FAIL] Scan:", err)
			return
		}

		if complete {
			fmt.Fprintln(out, "WARNING: Removes named NetBridge installations and backups. Active tunnels will disconnect.")
		} else {
			fmt.Fprintln(out, "WARNING: Removes tunnel configuration and credentials. Core and Manager retained.")
		}
		fmt.Fprintln(out, "Close all other NetBridge sessions before continuing.")
		for {
			fmt.Fprint(out, "Do you want to continue with uninstall? [y/N]: ")
			if !s.Scan() {
				return
			}
			v := strings.ToLower(strings.TrimSpace(s.Text()))
			if v == "" || v == "n" || v == "no" {
				fmt.Fprintln(out, "Cancelled. No files changed.")
				return
			}
			if v == "y" || v == "yes" {
				break
			}
			fmt.Fprintln(out, "Please enter yes or no.")
		}
		start := time.Now()
		var details bytes.Buffer
		err := rc34Uninstall(&details, complete)
		if complete {
			uiHeading(out, "COMPLETE UNINSTALL REPORT")
		} else {
			uiHeading(out, "TUNNEL UNINSTALL REPORT")
		}
		pass, skip, files, dirs, units := 0, 0, 0, 0, 0
		for _, line := range strings.Split(details.String(), "\n") {
			if strings.HasPrefix(line, "[PASS]") {
				pass++
			}
			if strings.HasPrefix(line, "[SKIP]") {
				skip++
			}
			var f, d int
			if n, _ := fmt.Sscanf(line, "[COUNT] Files=%d Directories=%d", &f, &d); n == 2 {
				files += f
				dirs += d
			}
			if strings.HasPrefix(line, "[PASS] Stopped:") {
				units++
			}
		}
		fmt.Fprintf(out, "  Verified operations : %d\n  Already absent      : %d\n  Files removed       : %d\n  Directories removed : %d\n  Units stopped       : %d\n  Elapsed             : %s\n", pass, skip, files, dirs, units, time.Since(start).Round(time.Millisecond))
		if err != nil {
			fmt.Fprintln(out, "[FAIL] Uninstall incomplete:", err)
		} else {
			fmt.Fprintln(out, "[PASS] Managed cleanup verified")
			if !complete {
				fmt.Fprintln(out, "[KEPT] Core, Manager and update store (not targeted)")
			}
		}
		if complete {
			fmt.Fprintln(out, "[KEPT] Shared system journal")
		} else {
			fmt.Fprintln(out, "[KEPT] Shared journal and coordination locks")
		}
		fmt.Fprintln(out, "[INFO] No dependency or firewall deletion authorized by native installer")
		fmt.Fprint(out, details.String())
		if complete && err == nil {
			rc35Exit = true
			fmt.Fprintln(out, "Thank you for using NetBridge Pro.")
			return
		}
		continue
	}
}
