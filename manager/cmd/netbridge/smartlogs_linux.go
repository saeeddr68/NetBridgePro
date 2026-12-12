//go:build linux

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const rc3621JournalConfig = "/etc/systemd/journald@netbridge.conf"
const rc3621JournalPolicy = "[Journal]\nStorage=persistent\nCompress=yes\nSystemMaxUse=100M\nSystemKeepFree=512M\nSystemMaxFileSize=8M\nRuntimeMaxUse=32M\nRuntimeKeepFree=32M\nMaxRetentionSec=7day\nMaxFileSec=1day\nRateLimitIntervalSec=30s\nRateLimitBurst=500\n"

func rc3621JournalOwned() (bool, error) {
	b, e := os.ReadFile(rc3621JournalConfig)
	if os.IsNotExist(e) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if e = managedTrustedFile(rc3621JournalConfig, false); e != nil {
		return false, e
	}
	if string(b) != rc3621JournalPolicy {
		return false, fmt.Errorf("foreign journal policy: refusing mutation")
	}
	return true, nil
}
func rc3621InstallJournal(tx *nativeTransaction) error {
	if e := nativeTrustedDirectory("/etc/systemd"); e != nil {
		return e
	}
	return tx.createFile(rc3621JournalConfig, []byte(rc3621JournalPolicy), 0644)
}
func rc3621StopJournal() error {
	for _, u := range []string{"systemd-journald@netbridge.socket", "systemd-journald-varlink@netbridge.socket", "systemd-journald@netbridge.service"} {
		if _, e := runCommand("/usr/bin/systemctl", "stop", u); e != nil {
			return fmt.Errorf("journal shutdown: %s: %w", u, e)
		}
	}
	return nil
}
func rc3621JournalArgs() []string {
	a := []string{"--no-pager", "-u", nativeServiceName, "-o", "json", "--output-fields=MESSAGE,PRIORITY,__REALTIME_TIMESTAMP"}
	v, e := runCommand("/usr/bin/systemctl", "show", nativeServiceName, "-p", "LogNamespace", "--value")
	if e == nil && strings.TrimSpace(v) == "netbridge" {
		a = append(a, "--namespace=netbridge")
	}
	return a
}
func rc3621Details(out io.Writer) {
	v, e := runCommand("/usr/bin/systemctl", "show", nativeServiceName, "-p", "ActiveEnterTimestamp", "--value")
	if e == nil {
		fmt.Fprintln(out, "Active since:", strings.TrimSpace(v))
	}
}

func rc3621Disk(out io.Writer) {
	var s syscall.Statfs_t
	if syscall.Statfs("/var/log", &s) == nil && s.Blocks > 0 {
		pct := 100 * (1 - float64(s.Bavail)/float64(s.Blocks))
		tag := "INFO"
		if pct >= 95 {
			tag = "ERROR"
		} else if pct >= 70 {
			tag = "WARN"
		}
		fmt.Fprintf(out, "[%s] Log filesystem used: %.1f%%\n", tag, pct)
	}
	owned, e := rc3621JournalOwned()
	if e == nil && owned && strings.Contains(strings.Join(rc3621JournalArgs(), " "), "--namespace=netbridge") {
		fmt.Fprintln(out, "[INFO] Dedicated journal policy: 100 MiB target / 7 days / 512 MiB free reserve")
	} else {
		fmt.Fprintln(out, "[WAIT] Dedicated journal protection not verified; fresh install required")
	}
}
func rc3621LogMenu(s *bufio.Scanner, out io.Writer) {
	for {
		clearMenuScreen(out)
		uiHeading(out, "SMART LOG VIEWER")
		showInstalledTunnelIdentity(out)
		rc3621Disk(out)
		fmt.Fprintln(out, "01. Recent Logs\n02. Live Logs\n03. Errors Only\n04. Warnings Only\n05. Connection Events\n06. Clear Logs\n00. Back")
		fmt.Fprint(out, "Select an option: ")
		if !s.Scan() {
			return
		}
		choice := releaseMenuChoice(s.Text())
		if choice == "00" {
			return
		}
		if choice == "06" {
			clearMenuScreen(out)
			uiHeading(out, "CLEAR NETBRIDGE LOGS")
			fmt.Fprintln(out, "Archived dedicated journal history will be removed. Active records may remain.")
			fmt.Fprint(out, "Type CLEAR to confirm: ")
			if !s.Scan() {
				return
			}
			if strings.EqualFold(strings.TrimSpace(s.Text()), "CLEAR") {
				if e := rc3622Clear(); e != nil {
					fmt.Fprintln(out, "[FAIL]", e)
				} else {
					fmt.Fprintln(out, "[PASS] Dedicated journal rotation and vacuum completed; active records may remain.")
				}
			} else {
				fmt.Fprintln(out, "Cancelled.")
			}
			fmt.Fprint(out, "Press ENTER to return: ")
			if !s.Scan() {
				return
			}
			continue
		}
		if choice != "01" && choice != "02" && choice != "03" && choice != "04" && choice != "05" {
			continue
		}
		clearMenuScreen(out)
		uiHeading(out, map[string]string{"01": "RECENT LOGS", "02": "LIVE LOGS", "03": "ERRORS ONLY", "04": "WARNINGS ONLY", "05": "CONNECTION EVENTS"}[choice]+" / UTC")
		showInstalledTunnelIdentity(out)
		uiRule(out)
		a := rc3621JournalArgs()
		if choice == "02" {
			rc3621Live(out, a)
			continue
		}
		a = append(a, "-n", "1000")
		if choice == "01" {
			a = append(rc3621JournalArgs(), "-n", "100")
		}
		fmt.Fprintln(out, "Showing matching records from bounded recent history.")
		data, e := runCommand("/usr/bin/journalctl", a...)
		if e != nil {
			fmt.Fprintln(out, "[FAIL] Journal read failed:", e)
		} else {
			rc3621Print(out, data, choice)
		}
		fmt.Fprint(out, "Press ENTER to return: ")
		if !s.Scan() {
			return
		}
	}
}
func rc3621Live(out io.Writer, a []string) {
	fmt.Fprintln(out, "Live logs - Ctrl+C to return (automatic refresh)\nWaiting for new events...")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", append(a, "-n", "20", "-f")...)
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		fmt.Fprintln(out, e)
		return
	}
	if e = cmd.Start(); e != nil {
		fmt.Fprintln(out, e)
		return
	}
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 4096), 256*1024)
	for sc.Scan() {
		if line, ok := rc3621Format(sc.Text(), "02"); ok {
			fmt.Fprintln(out, line)
		}
	}
	interrupted := ctx.Err() != nil
	cancel()
	waitErr := cmd.Wait()
	if !interrupted && waitErr != nil {
		fmt.Fprintln(out, "[WARN] Journal stream ended unexpectedly")
	}
	if sc.Err() != nil {
		fmt.Fprintln(out, "[WARN] Live log stream ended")
	}
	time.Sleep(100 * time.Millisecond)
}

func rc3622Clear() error {
	owned, e := rc3621JournalOwned()
	if e != nil {
		return e
	}
	if !owned {
		return fmt.Errorf("dedicated policy not owned")
	}
	v, e := runCommand("/usr/bin/systemctl", "show", nativeServiceName, "-p", "LogNamespace", "--value")
	if e != nil || strings.TrimSpace(v) != "netbridge" {
		return fmt.Errorf("dedicated namespace not verified")
	}
	// Refuse if another loaded service uses this namespace.
	units, e := runCommand("/usr/bin/systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager")
	if e != nil {
		return e
	}
	for _, line := range strings.Split(units, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == nativeServiceName {
			continue
		}
		if !strings.HasSuffix(f[0], ".service") {
			return fmt.Errorf("unexpected unit listing")
		}
		ns, e := runCommand("/usr/bin/systemctl", "show", f[0], "-p", "LogNamespace", "--value")
		if e != nil {
			return e
		}
		if strings.TrimSpace(ns) == "netbridge" {
			return fmt.Errorf("namespace shared with another service")
		}
	}
	for _, arg := range []string{"--rotate", "--vacuum-time=1s"} {
		if _, e := runCommand("/usr/bin/journalctl", "--namespace=netbridge", arg); e != nil {
			return e
		}
	}
	return nil
}
