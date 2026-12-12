package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

type quickServiceHealth struct {
	ActiveState   string
	SubState      string
	MainPID       int
	NRestarts     int
	UnitFileState string
}

func parseQuickServiceHealth(
	output string,
) (quickServiceHealth, error) {
	var health quickServiceHealth

	fields := make(map[string]string)

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)

		if line == "" {
			continue
		}

		key, value, ok := strings.Cut(line, "=")

		if !ok {
			return health, fmt.Errorf(
				"invalid service property",
			)
		}

		if _, exists := fields[key]; exists {
			return health, fmt.Errorf(
				"duplicate service property: %s", key,
			)
		}

		fields[key] = value
	}

	for _, key := range []string{
		"ActiveState",
		"SubState",
		"MainPID",
		"NRestarts",
		"UnitFileState",
	} {
		if _, ok := fields[key]; !ok {
			return health, fmt.Errorf(
				"missing service property: %s", key,
			)
		}
	}

	pid, err := strconv.Atoi(fields["MainPID"])

	if err != nil || pid < 0 {
		return health, fmt.Errorf("invalid service PID")
	}

	restarts, err := strconv.Atoi(fields["NRestarts"])

	if err != nil || restarts < 0 {
		return health, fmt.Errorf("invalid restart count")
	}

	health = quickServiceHealth{
		ActiveState:   fields["ActiveState"],
		SubState:      fields["SubState"],
		MainPID:       pid,
		NRestarts:     restarts,
		UnitFileState: fields["UnitFileState"],
	}

	return health, nil
}

func (h quickServiceHealth) healthy() bool {
	return h.ActiveState == "active" &&
		h.SubState == "running" &&
		h.MainPID > 0 &&
		h.NRestarts == 0
}

func readQuickServiceHealth(
	run commandRunner,
) (quickServiceHealth, error) {
	if run == nil {
		return quickServiceHealth{},
			fmt.Errorf("service runner required")
	}

	output, err := run(
		"/usr/bin/systemctl",
		"show",
		nativeServiceName,
		"-p", "ActiveState",
		"-p", "SubState",
		"-p", "MainPID",
		"-p", "NRestarts",
		"-p", "UnitFileState",
	)

	if err != nil {
		return quickServiceHealth{}, err
	}

	return parseQuickServiceHealth(output)
}

func enableQuickAutoStart(
	run commandRunner,
) (quickServiceHealth, error) {
	before, err := readQuickServiceHealth(run)

	if err != nil {
		return before, err
	}

	if !before.healthy() {
		return before, fmt.Errorf(
			"service health verification failed",
		)
	}

	if before.UnitFileState == "enabled" {
		return before, nil
	}

	if before.UnitFileState != "disabled" {
		return before, fmt.Errorf(
			"unexpected boot state: %s",
			before.UnitFileState,
		)
	}

	if _, err := run(
		"/usr/bin/systemctl",
		"enable",
		nativeServiceName,
	); err != nil {
		return before, fmt.Errorf(
			"automatic boot activation failed: %w", err,
		)
	}

	after, err := readQuickServiceHealth(run)

	if err != nil {
		return after, err
	}

	if after.UnitFileState != "enabled" {
		return after, fmt.Errorf(
			"automatic boot activation unconfirmed",
		)
	}

	if !after.healthy() ||
		after.MainPID != before.MainPID {
		return after, fmt.Errorf(
			"service health changed during activation",
		)
	}

	return after, nil
}

var quickFinalize = func(
	out io.Writer,
) {
	fmt.Fprintln(
		out,
		"Automatic boot start: not verified",
	)
}

func reportQuickFinalization(
	out io.Writer,
	run commandRunner,
) {
	health, err := enableQuickAutoStart(run)

	if err != nil {
		fmt.Fprintln(
			out,
			"Installation completed with a warning.",
		)

		fmt.Fprintln(out, "Final verification:", err)

		fmt.Fprintln(
			out,
			"Automatic boot start: not confirmed",
		)

		fmt.Fprintln(
			out,
			"Check Service Status before using the tunnel.",
		)

		return
	}

	fmt.Fprintln(
		out,
		"Installation completed successfully.",
	)

	fmt.Fprintln(out, "Service process health: OK")
	fmt.Fprintln(out, "Service PID:", health.MainPID)
	fmt.Fprintln(out, "Unexpected restarts:", health.NRestarts)
	fmt.Fprintln(out, "Automatic boot start: ENABLED")
}
