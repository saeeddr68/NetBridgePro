package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestReleaseMenuRoutes(t *testing.T) {
	expected := map[string]string{
		"01": "Install Tunnel",
		"02": "Manage Tunnels",
		"04": "Service Status",
		"05": "Server Information",
		"06": "Network Optimization",
		"07": "Connection Tester",

		"09": "Advanced Settings",
		"10": "Uninstall",
	}

	for choice, legacy := range expected {
		t.Run(choice, func(t *testing.T) {
			var out bytes.Buffer
			calls := 0

			code := runReleaseMenu(
				strings.NewReader(choice+"\n00\n"),
				&out,
				func(
					action string,
					scanner *bufio.Scanner,
					out io.Writer,
				) {
					calls++

					if action != legacy {
						t.Fatalf(
							"expected %s, got %s",
							legacy, action,
						)
					}
				},
				nil,
			)

			if code != 0 || calls != 1 {
				t.Fatal("incorrect menu dispatch")
			}
		})
	}
}

func TestReleaseMenuInventory(t *testing.T) {
	saved := releaseLivePortCall
	defer func() { releaseLivePortCall = saved }()

	releaseLivePortCall = func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		if req.Action != "status" {
			t.Fatal("unexpected control request")
		}

		return controlIPCResponse{
			Version:   1,
			OK:        true,
			Role:      "Server",
			Connected: false,
		}, nil
	}

	var out bytes.Buffer
	reads := 0

	code := runReleaseMenu(
		strings.NewReader(
			"\u06f0\u06f3\n00\n00\n",
		),
		&out,
		nil,
		func() (managedPortInventory, error) {
			reads++

			return parseManagedPorts(
				[]byte(managedIranFixture),
			)
		},
	)

	if code != 0 || reads != 1 {
		t.Fatalf(
			"port inventory routing failed: code=%d reads=%d",
			code, reads,
		)
	}

	for _, value := range []string{
		"PORT MANAGEMENT",
		"Local role      : SERVER",
		"8443",
		"2096",
		"Configuration: LOCAL ONLY",
		"Traffic: NOT TESTED",
		"01. Add Port",
		"02. Edit Port",
		"03. Remove Port",
	} {
		if !strings.Contains(out.String(), value) {
			t.Fatalf("missing output: %s", value)
		}
	}

	for _, value := range []string{
		"MAPPING 01",
		"01. List Ports",
		"Configuration: SYNCHRONIZED",
	} {
		if strings.Contains(out.String(), value) {
			t.Fatalf("unexpected output: %s", value)
		}
	}
}

func TestReleaseMenuMutationDisabled(t *testing.T) {
	saved := releaseLivePortCall
	defer func() { releaseLivePortCall = saved }()

	reads := 0

	releaseLivePortCall = func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		switch req.Action {
		case "status":
			return controlIPCResponse{
				Version:   1,
				OK:        true,
				Role:      "Client",
				Connected: false,
			}, nil

		case "ports-list":
			reads++

			return controlIPCResponse{
				Version:   1,
				OK:        true,
				Role:      "Client",
				Connected: false,
			}, nil

		default:
			t.Fatal("unexpected mutation request")
			return controlIPCResponse{}, nil
		}
	}

	var out bytes.Buffer

	runReleaseMenu(
		strings.NewReader(
			"03\n01\n\n02\n\n03\n\n00\n00\n",
		),
		&out,
		func(string, *bufio.Scanner, io.Writer) {
			t.Fatal("unexpected legacy dispatch")
		},
		func() (managedPortInventory, error) {
			return managedPortInventory{
				Role:       "Client",
				TunnelPort: 8080,
			}, nil
		},
	)

	if reads != 3 {
		t.Fatalf("inventory requests=%d want=3", reads)
	}

	if strings.Count(
		out.String(),
		"Live control unavailable. No changes applied.",
	) != 3 {
		t.Fatal("mutation protection failed")
	}
}

func TestReleaseMenuUpdate(t *testing.T) {
	saved := nativeUpdateCenterBackend
	nativeUpdateCenterBackend = updateCenterBackend{}
	defer func() { nativeUpdateCenterBackend = saved }()
	var out bytes.Buffer

	runReleaseMenu(
		strings.NewReader(
			"08\n01\n02\n03\n04\n06\n00\n00\n",
		),
		&out,
		nil,
		nil,
	)

	text := out.String()

	for _, value := range []string{
		"UPDATE CENTER",
		"Update Core Online",
		"Update Core Offline",
		"Update Manager Online",
		"Update Manager Offline",
		"Installed Versions",
		"Automatic rollback is not enabled.",
	} {
		if !strings.Contains(text, value) {
			t.Fatalf("missing output: %s", value)
		}
	}

	if strings.Count(
		text, "Update installation is disabled.",
	) != 4 {
		t.Fatal("update safety guard failed")
	}
}

func TestReleaseMenuReadFailure(t *testing.T) {
	saved := releaseLivePortCall
	defer func() { releaseLivePortCall = saved }()

	releaseLivePortCall = func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		if req.Action != "status" {
			t.Fatal("unexpected control request")
		}

		return controlIPCResponse{
			Version: 1,
			OK:      true,
			Role:    "Server",
		}, nil
	}

	var out bytes.Buffer

	runReleaseMenu(
		strings.NewReader("03\n00\n00\n"),
		&out,
		nil,
		func() (managedPortInventory, error) {
			return managedPortInventory{},
				fmt.Errorf("injected failure")
		},
	)

	if !strings.Contains(
		out.String(),
		"Unable to read ports:",
	) {
		t.Fatal("inventory failure hidden")
	}
}

func TestReleaseMenuExit(t *testing.T) {
	for _, input := range []string{
		"00\n", "0\n", "q\n", "exit\n", "",
	} {
		var out bytes.Buffer

		if runReleaseMenu(
			strings.NewReader(input),
			&out,
			nil,
			nil,
		) != 0 {
			t.Fatal("exit failed")
		}
	}
}

func TestReleaseMenuInvalid(t *testing.T) {
	var out bytes.Buffer

	runReleaseMenu(
		strings.NewReader("99\n00\n"),
		&out,
		nil,
		nil,
	)

	if !strings.Contains(
		out.String(), "Invalid option.",
	) {
		t.Fatal("invalid option not reported")
	}
}
