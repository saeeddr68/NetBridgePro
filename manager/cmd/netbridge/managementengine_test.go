package main

import (
	"fmt"
	"testing"
	"time"
)

func managedTestWait(time.Duration) {}

func TestManagedActions(t *testing.T) {
	for _, action := range []tunnelAction{
		tunnelStart,
		tunnelStop,
		tunnelRestart,
		tunnelEnable,
		tunnelDisable,
	} {
		t.Run(string(action), func(t *testing.T) {
			active := "active"
			sub := "running"
			boot := "disabled"
			pid := 100
			changes := 0

			if action == tunnelStart {
				active = "inactive"
				sub = "dead"
				pid = 0
			}

			if action == tunnelDisable {
				boot = "enabled"
			}

			run := func(
				command string,
				args ...string,
			) (string, error) {
				if command != "/usr/bin/systemctl" ||
					len(args) < 2 ||
					args[1] != nativeServiceName {
					return "", fmt.Errorf(
						"unexpected command",
					)
				}

				if args[0] == "show" {
					if len(args) >= 4 &&
						args[3] == "LoadState" {
						return "loaded\n", nil
					}

					return quickHealthFixture(
						active, sub, boot, pid, 0,
					), nil
				}

				if args[0] != string(action) ||
					len(args) != 2 {
					return "", fmt.Errorf(
						"unexpected action",
					)
				}

				changes++

				switch action {
				case tunnelStart, tunnelRestart:
					active = "active"
					sub = "running"
					pid = 200

				case tunnelStop:
					active = "inactive"
					sub = "dead"
					pid = 0

				case tunnelEnable:
					boot = "enabled"

				case tunnelDisable:
					boot = "disabled"
				}

				return "", nil
			}

			_, err := executeManagedAction(
				action, run, managedTestWait,
			)

			if err != nil {
				t.Fatal(err)
			}

			if changes != 1 {
				t.Fatal("unexpected action count")
			}
		})
	}
}

func TestManagedInvalidAction(t *testing.T) {
	calls := 0

	run := func(
		string, ...string,
	) (string, error) {
		calls++
		return "", nil
	}

	_, err := executeManagedAction(
		tunnelAction("daemon-reload"),
		run,
		managedTestWait,
	)

	if err == nil || calls != 0 {
		t.Fatal("unsupported action executed")
	}
}

func TestManagedMissingService(t *testing.T) {
	calls := 0

	run := func(
		string, ...string,
	) (string, error) {
		calls++
		return "not-found\n", nil
	}

	_, err := executeManagedAction(
		tunnelStart, run, managedTestWait,
	)

	if err == nil || calls != 1 {
		t.Fatal("missing service accepted")
	}
}

func TestManagedIdempotentStart(t *testing.T) {
	changes := 0

	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "show" {
			if len(args) >= 4 &&
				args[3] == "LoadState" {
				return "loaded\n", nil
			}

			return quickHealthFixture(
				"active", "running",
				"enabled", 100, 0,
			), nil
		}

		changes++
		return "", nil
	}

	_, err := executeManagedAction(
		tunnelStart, run, managedTestWait,
	)

	if err != nil || changes != 0 {
		t.Fatal("running service unnecessarily modified")
	}
}

func TestManagedUnconfirmedStop(t *testing.T) {
	changes := 0

	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "show" {
			if len(args) >= 4 &&
				args[3] == "LoadState" {
				return "loaded\n", nil
			}

			return quickHealthFixture(
				"active", "running",
				"enabled", 100, 0,
			), nil
		}

		changes++
		return "", nil
	}

	_, err := executeManagedAction(
		tunnelStop, run, managedTestWait,
	)

	if err == nil || changes != 1 {
		t.Fatal("unconfirmed stop accepted")
	}
}

func TestManagedCommandFailure(t *testing.T) {
	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "show" {
			if len(args) >= 4 &&
				args[3] == "LoadState" {
				return "loaded\n", nil
			}

			return quickHealthFixture(
				"active", "running",
				"enabled", 100, 0,
			), nil
		}

		return "", fmt.Errorf("injected failure")
	}

	if _, err := executeManagedAction(
		tunnelRestart, run, managedTestWait,
	); err == nil {
		t.Fatal("command failure ignored")
	}
}

func TestManagedMaskedService(t *testing.T) {
	changes := 0

	run := func(
		command string,
		args ...string,
	) (string, error) {
		if args[0] == "show" {
			if len(args) >= 4 &&
				args[3] == "LoadState" {
				return "loaded\n", nil
			}

			return quickHealthFixture(
				"inactive", "dead",
				"masked", 0, 0,
			), nil
		}

		changes++
		return "", nil
	}

	_, err := executeManagedAction(
		tunnelStart, run, managedTestWait,
	)

	if err == nil || changes != 0 {
		t.Fatal("masked service modified")
	}
}
