package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func quickHealthFixture(
	active, sub, boot string,
	pid, restarts int,
) string {
	return fmt.Sprintf(
		"ActiveState=%s\nSubState=%s\n"+
			"MainPID=%d\nNRestarts=%d\n"+
			"UnitFileState=%s\n",
		active, sub, pid, restarts, boot,
	)
}

func TestQuickServiceParser(t *testing.T) {
	health, err := parseQuickServiceHealth(
		quickHealthFixture(
			"active", "running", "enabled", 123, 0,
		),
	)

	if err != nil ||
		!health.healthy() ||
		health.MainPID != 123 {
		t.Fatal("valid health rejected")
	}
}

func TestQuickServiceMalformed(t *testing.T) {
	valid := quickHealthFixture(
		"active", "running", "enabled", 123, 0,
	)

	for _, input := range []string{
		"",
		"ActiveState=active",
		valid + "MainPID=456\n",
		strings.Replace(valid, "123", "abc", 1),
		strings.Replace(valid, "123", "-1", 1),
	} {
		if _, err := parseQuickServiceHealth(input); err == nil {
			t.Fatal("malformed health accepted")
		}
	}
}

func TestQuickServiceEnable(t *testing.T) {
	enabled := false
	enableCalls := 0

	run := func(
		command string,
		args ...string,
	) (string, error) {
		if command != "/usr/bin/systemctl" ||
			len(args) < 2 ||
			args[1] != nativeServiceName {
			return "", fmt.Errorf("unexpected command")
		}

		switch args[0] {
		case "show":
			boot := "disabled"

			if enabled {
				boot = "enabled"
			}

			return quickHealthFixture(
				"active", "running", boot, 123, 0,
			), nil

		case "enable":
			if len(args) != 2 {
				return "", fmt.Errorf("unexpected enable arguments")
			}

			enabled = true
			enableCalls++
			return "", nil

		default:
			return "", fmt.Errorf("unexpected operation")
		}
	}

	health, err := enableQuickAutoStart(run)

	if err != nil ||
		health.UnitFileState != "enabled" ||
		enableCalls != 1 {
		t.Fatal("automatic boot activation failed", err)
	}

	if _, err := enableQuickAutoStart(run); err != nil {
		t.Fatal(err)
	}

	if enableCalls != 1 {
		t.Fatal("already enabled service changed")
	}
}

func TestQuickServiceUnhealthy(t *testing.T) {
	for _, fixture := range []string{
		quickHealthFixture(
			"inactive", "dead", "disabled", 0, 0,
		),
		quickHealthFixture(
			"active", "running", "disabled", 123, 1,
		),
		quickHealthFixture(
			"active", "running", "disabled", 0, 0,
		),
		quickHealthFixture(
			"active", "running", "masked", 123, 0,
		),
	} {
		calls := 0

		run := func(
			command string,
			args ...string,
		) (string, error) {
			calls++
			return fixture, nil
		}

		if _, err := enableQuickAutoStart(run); err == nil {
			t.Fatal("unsafe service accepted")
		}

		if calls != 1 {
			t.Fatal("unsafe service was modified")
		}
	}
}

func TestQuickServiceEnableFailure(t *testing.T) {
	var output bytes.Buffer

	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "enable" {
			return "", fmt.Errorf("injected failure")
		}

		return quickHealthFixture(
			"active", "running", "disabled", 123, 0,
		), nil
	}

	reportQuickFinalization(&output, run)

	if strings.Contains(
		output.String(),
		"Installation completed successfully.",
	) {
		t.Fatal("false installation success")
	}

	if !strings.Contains(
		output.String(), "not confirmed",
	) {
		t.Fatal("activation warning missing")
	}
}

func TestQuickServiceUnconfirmedEnable(t *testing.T) {
	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "enable" {
			return "", nil
		}

		return quickHealthFixture(
			"active", "running", "disabled", 123, 0,
		), nil
	}

	if _, err := enableQuickAutoStart(run); err == nil {
		t.Fatal("unconfirmed enable accepted")
	}
}

func TestQuickServicePIDChanged(t *testing.T) {
	enabled := false

	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "enable" {
			enabled = true
			return "", nil
		}

		if enabled {
			return quickHealthFixture(
				"active", "running", "enabled", 456, 0,
			), nil
		}

		return quickHealthFixture(
			"active", "running", "disabled", 123, 0,
		), nil
	}

	if _, err := enableQuickAutoStart(run); err == nil {
		t.Fatal("unexpected PID change accepted")
	}
}
