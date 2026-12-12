//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func uninstallManagerName(name string) bool {
	switch name {
	case "netbridge", "netbridge-amd64", "netbridge-arm64":
		return true
	default:
		return false
	}
}

func uninstallControlExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func uninstallControlInventory(p *reviewedUninstallPlan) error {
	state, err := rc34Fields(rc364ControlUnit)
	if err != nil {
		return err
	}

	loaded := state["LoadState"] != "not-found"

	if loaded {
		if state["FragmentPath"] != rc364ControlUnitPath {
			return fmt.Errorf("unverified control unit location")
		}

		command := state["ExecStart"]

		if !strings.Contains(
			command,
			"path="+rc364ControlBinary+" ;",
		) || !strings.Contains(
			command,
			rc364ControlBinary+" control-service ",
		) {
			return fmt.Errorf("unverified control executable")
		}

		p.Units = append(p.Units, rc364ControlUnit)
	}

	unitExists, err := uninstallControlExists(
		rc364ControlUnitPath,
	)
	if err != nil {
		return err
	}

	if unitExists {
		if err := managedTrustedFile(
			rc364ControlUnitPath, false,
		); err != nil {
			return err
		}

		data, err := os.ReadFile(rc364ControlUnitPath)
		if err != nil {
			return err
		}

		text := string(data)

		if !strings.Contains(
			text,
			"Description=NetBridge authenticated live control",
		) || !strings.Contains(
			text,
			"ExecStart="+rc364ControlBinary+" control-service ",
		) {
			return fmt.Errorf("unrecognized control unit")
		}
	}

	binaryExists, err := uninstallControlExists(
		rc364ControlBinary,
	)
	if err != nil {
		return err
	}

	if binaryExists {
		if err := managedTrustedFile(
			rc364ControlBinary, true,
		); err != nil {
			return err
		}
	}

	// Existing installation evidence is required.
	// Unknown orphaned resources remain untouched.
	if !loaded && !unitExists {
		return nil
	}

	if !binaryExists {
		return fmt.Errorf(
			"control binary missing; ownership verification required",
		)
	}

	if err := controlOperationPending(
		controlServiceState,
	); err != nil {
		return err
	}

	paths := []string{
		rc364ControlUnitPath,
		controlServicePKI,
		controlServiceState,
	}

	if p.Complete {
		paths = append(paths, rc364ControlBinary)
	} else {
		p.Retained = append(
			p.Retained, rc364ControlBinary,
		)
	}

	for _, path := range paths {
		if err := reviewAddPath(&p.Paths, path); err != nil {
			return err
		}
	}

	return nil
}

func uninstallControlExecute(
	out io.Writer,
	p reviewedUninstallPlan,
) error {
	approved := make(map[string]bool)

	for _, path := range p.Paths {
		approved[path] = true
	}

	hasUnit := false

	for _, unit := range p.Units {
		if unit == rc364ControlUnit {
			hasUnit = true
			break
		}
	}

	if !hasUnit && !approved[rc364ControlUnitPath] {
		return nil
	}

	if hasUnit {
		if _, err := rc34System(
			"stop", rc364ControlUnit,
		); err != nil {
			return err
		}

		state, err := rc34Fields(rc364ControlUnit)
		if err != nil {
			return err
		}

		if state["MainPID"] != "0" ||
			state["ControlPID"] != "0" ||
			(state["ActiveState"] != "inactive" &&
				state["ActiveState"] != "failed") {
			return fmt.Errorf("control shutdown unconfirmed")
		}

		if _, err := rc34System(
			"disable", rc364ControlUnit,
		); err != nil {
			return err
		}

		fmt.Fprintln(out, "[PASS] Stopped:", rc364ControlUnit)
	}

	// Credentials and durable state are removed only
	// through the existing approved filesystem guard.
	for _, path := range []string{
		controlServicePKI,
		controlServiceState,
		rc364ControlUnitPath,
		rc364ControlBinary,
	} {
		if !approved[path] {
			continue
		}

		exists, err := uninstallControlExists(path)
		if err != nil {
			return err
		}

		if !exists {
			continue
		}

		if err := rc36RemoveCounted(out, path); err != nil {
			return err
		}
	}

	if _, err := rc34System("daemon-reload"); err != nil {
		return err
	}

	state, err := rc34Fields(rc364ControlUnit)
	if err != nil {
		return err
	}

	if state["LoadState"] != "not-found" {
		return fmt.Errorf("control service remains")
	}

	// The running service normally removes its own
	// socket during graceful shutdown.
	// Never recursively delete an unapproved runtime tree.
	for _, path := range []string{
		"/run/netbridge-control",
		"/run/netbridge-telemetry",
	} {
		entries, err := os.ReadDir(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}

		if len(entries) != 0 {
			fmt.Fprintln(
				out, "[RETAINED] Runtime inventory:", path,
			)
		} else {
			fmt.Fprintln(
				out, "[RETAINED] Empty runtime directory:",
				filepath.Clean(path),
			)
		}
	}

	fmt.Fprintln(out, "[PASS] Control service absent")

	return nil
}
