package main

import (
	"fmt"
	"strings"
	"time"
)

type tunnelAction string

const (
	tunnelStart   tunnelAction = "start"
	tunnelStop    tunnelAction = "stop"
	tunnelRestart tunnelAction = "restart"
	tunnelEnable  tunnelAction = "enable"
	tunnelDisable tunnelAction = "disable"
)

func managedActionValid(action tunnelAction) bool {
	switch action {
	case tunnelStart, tunnelStop, tunnelRestart,
		tunnelEnable, tunnelDisable:
		return true
	default:
		return false
	}
}

func managedRunning(h quickServiceHealth) bool {
	return h.ActiveState == "active" &&
		h.SubState == "running" &&
		h.MainPID > 0
}

func managedStopped(h quickServiceHealth) bool {
	return h.ActiveState == "inactive" &&
		h.SubState == "dead" &&
		h.MainPID == 0
}

func managedServiceLoaded(run commandRunner) error {
	if run == nil {
		return fmt.Errorf("service runner required")
	}

	output, err := run(
		"/usr/bin/systemctl",
		"show",
		nativeServiceName,
		"-p", "LoadState",
		"--value",
	)

	if err != nil {
		return err
	}

	if strings.TrimSpace(output) != "loaded" {
		return fmt.Errorf(
			"NetBridge service is not installed or loaded",
		)
	}

	return nil
}

func managedActionComplete(
	action tunnelAction,
	before, after quickServiceHealth,
) bool {
	switch action {
	case tunnelStart:
		return managedRunning(after)

	case tunnelStop:
		return managedStopped(after)

	case tunnelRestart:
		return managedRunning(after) &&
			(before.MainPID == 0 ||
				after.MainPID != before.MainPID)

	case tunnelEnable:
		return after.UnitFileState == "enabled" &&
			before.MainPID == after.MainPID &&
			before.ActiveState == after.ActiveState

	case tunnelDisable:
		return after.UnitFileState == "disabled" &&
			before.MainPID == after.MainPID &&
			before.ActiveState == after.ActiveState
	}

	return false
}

func executeManagedAction(
	action tunnelAction,
	run commandRunner,
	wait func(time.Duration),
) (quickServiceHealth, error) {
	var empty quickServiceHealth

	if !managedActionValid(action) {
		return empty, fmt.Errorf(
			"unsupported management action",
		)
	}

	if run == nil || wait == nil {
		return empty, fmt.Errorf(
			"management callbacks required",
		)
	}

	if err := managedServiceLoaded(run); err != nil {
		return empty, err
	}

	before, err := readQuickServiceHealth(run)

	if err != nil {
		return empty, err
	}

	if before.UnitFileState == "masked" ||
		before.UnitFileState == "masked-runtime" {
		return before, fmt.Errorf(
			"service is masked",
		)
	}

	// Avoid unnecessary service changes.
	switch action {
	case tunnelStart:
		if managedRunning(before) {
			return before, nil
		}

	case tunnelStop:
		if managedStopped(before) {
			return before, nil
		}

	case tunnelEnable:
		if before.UnitFileState == "enabled" {
			return before, nil
		}

	case tunnelDisable:
		if before.UnitFileState == "disabled" {
			return before, nil
		}
	}

	if _, err := run(
		"/usr/bin/systemctl",
		string(action),
		nativeServiceName,
	); err != nil {
		return before, fmt.Errorf(
			"%s failed: %w", action, err,
		)
	}

	var after quickServiceHealth

	for attempt := 0; attempt < 5; attempt++ {
		after, err = readQuickServiceHealth(run)

		if err != nil {
			return after, err
		}

		if managedActionComplete(
			action, before, after,
		) {
			return after, nil
		}

		if attempt < 4 {
			wait(time.Second)
		}
	}

	return after, fmt.Errorf(
		"%s completed without verified final state",
		action,
	)
}
