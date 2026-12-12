package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestFix3AdvancedDirectBack(t *testing.T) {
	var out bytes.Buffer
	calls := []string{}

	oldExit := rc35Exit
	oldReturn := rc35MainReturn

	rc35Exit = false
	rc35MainReturn = false

	defer func() {
		rc35Exit = oldExit
		rc35MainReturn = oldReturn
	}()

	code := runReleaseMenu(
		strings.NewReader("09\n00\n02\n00\n00\n"),
		&out,
		func(action string, s *bufio.Scanner, w io.Writer) {
			calls = append(calls, action)

			switch action {
			case "Advanced Settings":
				advancedTunnelSettings(s, w)
			case "Manage Tunnels":
				if !s.Scan() || releaseMenuChoice(s.Text()) != "00" {
					t.Fatal("management back input missing")
				}
			default:
				t.Fatalf("unexpected route: %s", action)
			}
		},
		nil,
	)

	if code != 0 {
		t.Fatalf("exit code: %d", code)
	}

	if strings.Join(calls, ",") != "Advanced Settings,Manage Tunnels" {
		t.Fatalf("incorrect routes: %v", calls)
	}

	if strings.Contains(out.String(), "Run again / Refresh") {
		t.Fatal("redundant navigation menu")
	}

	if strings.Contains(out.String(), "Invalid option.") {
		t.Fatal("unexpected invalid option")
	}
}

func TestFix3ManagementEmptyInput(t *testing.T) {
	var out bytes.Buffer
	actions := 0

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			return managedMenuFixture(), nil
		},
		action: func(a tunnelAction) (quickServiceHealth, error) {
			actions++
			return managedMenuFixture(), nil
		},
		logs: func() (string, error) {
			return "", nil
		},
	}

	managementMenu(
		bufio.NewScanner(strings.NewReader("\n \n07\n00\n")),
		&out,
		backend,
	)

	if actions != 0 {
		t.Fatal("unexpected service mutation")
	}

	if strings.Contains(out.String(), "Invalid option.") {
		t.Fatal("empty input reported as invalid")
	}
}

func TestFix3ManagementInvalidInput(t *testing.T) {
	var out bytes.Buffer

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			return managedMenuFixture(), nil
		},
		action: func(a tunnelAction) (quickServiceHealth, error) {
			t.Fatal("unexpected action")
			return quickServiceHealth{}, nil
		},
		logs: func() (string, error) {
			return "", nil
		},
	}

	managementMenu(
		bufio.NewScanner(strings.NewReader("99\n00\n")),
		&out,
		backend,
	)

	if !strings.Contains(out.String(), "Invalid option.") {
		t.Fatal("invalid input warning was suppressed")
	}
}

func TestFix3ManagementIdentity(t *testing.T) {
	oldName := installedTunnelName
	oldRole := installedTunnelRole

	defer func() {
		installedTunnelName = oldName
		installedTunnelRole = oldRole
	}()

	installedTunnelName = func() string {
		return "iran arvan"
	}

	installedTunnelRole = func() string {
		return "server"
	}

	var out bytes.Buffer

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			return managedMenuFixture(), nil
		},
		action: func(a tunnelAction) (quickServiceHealth, error) {
			t.Fatal("unexpected action")
			return quickServiceHealth{}, nil
		},
		logs: func() (string, error) {
			return "", nil
		},
	}

	managementMenu(
		bufio.NewScanner(strings.NewReader("00\n")),
		&out,
		backend,
	)

	if strings.Count(out.String(), "SERVER (iran arvan)") != 1 {
		t.Fatal("incorrect identity display")
	}
}

func TestFix3RenameClearsTerminal(t *testing.T) {
	oldRole := installedTunnelRole

	defer func() {
		installedTunnelRole = oldRole
	}()

	installedTunnelRole = func() string {
		return ""
	}

	var raw bytes.Buffer

	renameTunnelMenu(
		bufio.NewScanner(strings.NewReader("")),
		oceanWriter{out: &raw},
	)

	if !strings.HasPrefix(raw.String(), "\x1b[2J\x1b[H") {
		t.Fatal("rename page did not clear terminal")
	}
}

func TestFix3BuildIdentification(t *testing.T) {
	var out bytes.Buffer

	printReleaseMenu(&out)

	if !strings.Contains(out.String(), "BUILD: "+version) {
		t.Fatal("incorrect build identification")
	}
}
