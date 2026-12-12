package main

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestRenameTunnelMenu(t *testing.T) {
	oldName := installedTunnelName
	oldRole := installedTunnelRole
	oldRename := renameInstalledTunnel

	defer func() {
		installedTunnelName = oldName
		installedTunnelRole = oldRole
		renameInstalledTunnel = oldRename
	}()

	installedTunnelRole = func() string {
		return "server"
	}

	installedTunnelName = func() string {
		return "Iran"
	}

	cases := []struct {
		input string
		calls int
		fail  bool
		want  string
	}{
		{"Tehran\nY\n", 1, false, "[PASS]"},
		{"Tehran\n YES \n", 1, false, "[PASS]"},
		{"Tehran\nn\n", 0, false, "Cancelled"},
		{"\n", 0, false, "Cancelled"},
		{"Iran\n", 0, false, "unchanged"},
		{"../bad\nTehran\ny\n", 1, false, "[PASS]"},
		{"Tehran\ny\n", 1, true, "[FAIL]"},
		{"Tehran\n", 0, false, "Confirm rename"},
	}

	for _, tc := range cases {
		calls := 0

		renameInstalledTunnel = func(name string) error {
			calls++

			if name != "Tehran" {
				t.Fatalf("unexpected name: %q", name)
			}

			if tc.fail {
				return fmt.Errorf("test failure")
			}

			return nil
		}

		var out bytes.Buffer

		renameTunnelMenu(
			bufio.NewScanner(strings.NewReader(tc.input)),
			&out,
		)

		if calls != tc.calls {
			t.Fatalf("calls=%d; want=%d", calls, tc.calls)
		}

		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("missing %q in %q", tc.want, out.String())
		}
	}
}

func TestRenameTunnelWithoutInstallation(t *testing.T) {
	oldRole := installedTunnelRole
	oldRename := renameInstalledTunnel

	defer func() {
		installedTunnelRole = oldRole
		renameInstalledTunnel = oldRename
	}()

	installedTunnelRole = func() string { return "" }

	renameInstalledTunnel = func(string) error {
		t.Fatal("rename called without installation")
		return nil
	}

	var out bytes.Buffer

	renameTunnelMenu(
		bufio.NewScanner(strings.NewReader("Iran\ny\n")),
		&out,
	)

	if !strings.Contains(out.String(), "No recognized tunnel") {
		t.Fatal(out.String())
	}
}

func TestAdvancedTunnelSettingsRename(t *testing.T) {
	oldName := installedTunnelName
	oldRole := installedTunnelRole
	oldRename := renameInstalledTunnel

	defer func() {
		installedTunnelName = oldName
		installedTunnelRole = oldRole
		renameInstalledTunnel = oldRename
	}()

	current := "Iran"
	calls := 0

	installedTunnelRole = func() string {
		return "server"
	}

	installedTunnelName = func() string {
		return current
	}

	renameInstalledTunnel = func(name string) error {
		calls++
		current = name
		return nil
	}

	var out bytes.Buffer

	advancedTunnelSettings(
		bufio.NewScanner(
			strings.NewReader("01\nTehran\ny\n\n00\n"),
		),
		&out,
	)

	if calls != 1 || current != "Tehran" {
		t.Fatal("rename navigation failed")
	}

	if !strings.Contains(out.String(), "SERVER (Tehran)") {
		t.Fatal("updated identity not displayed")
	}
}
