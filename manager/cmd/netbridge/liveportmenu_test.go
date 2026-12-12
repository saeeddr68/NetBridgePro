package main

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"
)

func livePortUXTestInventory() managedPortInventory {
	return managedPortInventory{
		Role:       "Server",
		TunnelPort: 8080,
		Rows: []managedPortRow{
			{
				Name:        "tcp-8443",
				Protocol:    "TCP",
				IranPort:    8443,
				ForeignPort: 8443,
			},
			{
				Name:        "tcp-2096",
				Protocol:    "TCP",
				IranPort:    2096,
				ForeignPort: 2096,
			},
		},
	}
}

func TestLivePortMenuActions(t *testing.T) {
	cases := []struct {
		name    string
		action  string
		input   string
		oldPort int
		newPort int
		calls   int
		result  string
	}{
		{
			"add-yes", "add", "18443\ny\n\n",
			0, 18443, 1,
			"PORT ADDED SUCCESSFULLY",
		},
		{
			"edit-yes", "edit", "1\n18444\nyes\n\n",
			8443, 18444, 1,
			"PORT UPDATED SUCCESSFULLY",
		},
		{
			"remove-yes", "remove", "1\nYES\n\n",
			8443, 0, 1,
			"PORT REMOVED SUCCESSFULLY",
		},
		{
			"add-no", "add", "18443\nn\n",
			0, 0, 0, "",
		},
		{
			"edit-no", "edit", "1\n18444\nno\n",
			0, 0, 0, "",
		},
		{
			"remove-no", "remove", "1\nNO\n",
			0, 0, 0, "",
		},
		{
			"old-apply", "add", "18443\nAPPLY\n",
			0, 0, 0, "",
		},
		{
			"old-remove", "remove", "1\nREMOVE\n",
			0, 0, 0, "",
		},
		{
			"empty-confirmation", "add", "18443\n\n",
			0, 0, 0, "",
		},
		{
			"invalid-confirmation", "add", "18443\n99\n",
			0, 0, 0, "",
		},
		{
			"reserved-port", "add", "8080\n\n",
			0, 0, 0, "",
		},
		{
			"duplicate-port", "add", "8443\n\n",
			0, 0, 0, "",
		},
		{
			"invalid-port", "add", "65536\n\n",
			0, 0, 0, "",
		},
		{
			"eof-confirmation", "add", "18443\n",
			0, 0, 0, "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutations := 0
			inventory := livePortUXTestInventory()

			call := func(
				req controlIPCRequest,
			) (controlIPCResponse, error) {
				if req.Action == "ports-change" {
					mutations++

					if req.Port == nil ||
						req.Port.Action != tc.action ||
						req.Port.OldPort != tc.oldPort ||
						req.Port.NewPort != tc.newPort {
						t.Fatal("incorrect mutation")
					}

					switch tc.action {
					case "add":
						inventory.Rows = append(
							inventory.Rows,
							managedPortRow{
								IranPort:    tc.newPort,
								ForeignPort: tc.newPort,
								Protocol:    "TCP",
							},
						)

					case "edit":
						inventory.Rows[0].IranPort =
							tc.newPort

						inventory.Rows[0].ForeignPort =
							tc.newPort

					case "remove":
						inventory.Rows = inventory.Rows[1:]
					}

					return controlIPCResponse{
						Version:   1,
						OK:        true,
						Role:      "Client",
						Connected: true,
					}, nil
				}

				if req.Action != "ports-list" {
					t.Fatal("unexpected action")
				}

				snapshot := inventory

				snapshot.Rows = append(
					[]managedPortRow(nil),
					inventory.Rows...,
				)

				return controlIPCResponse{
					Version:   1,
					OK:        true,
					Connected: true,
					Role:      "Client",
					Inventory: &snapshot,
				}, nil
			}

			var out bytes.Buffer

			livePortMenuChange(
				bufio.NewScanner(
					strings.NewReader(tc.input),
				),
				&out,
				call,
				tc.action,
			)

			if mutations != tc.calls {
				t.Fatalf("mutations=%d want=%d",
					mutations, tc.calls)
			}

			if tc.result != "" {
				for _, expected := range []string{
					tc.result,
					"Transaction: COMMITTED",
					"Synchronization: VERIFIED",
					"Elapsed:",
					"Press ENTER to return to menu",
				} {
					if !strings.Contains(
						out.String(), expected,
					) {
						t.Fatal("missing:", expected)
					}
				}
			}

			if tc.calls == 0 &&
				strings.Contains(out.String(), "SUCCESSFULLY") {
				t.Fatal("false success on cancelled operation")
			}
		})
	}
}

func TestLivePortMenuFailClosed(t *testing.T) {
	inventory := livePortUXTestInventory()

	cases := []struct {
		name     string
		response controlIPCResponse
		err      error
	}{
		{
			name: "socket unavailable",
			err:  errors.New("socket unavailable"),
		},
		{
			name: "disconnected",
			response: controlIPCResponse{
				OK:        true,
				Role:      "Client",
				Inventory: &inventory,
			},
		},
		{
			name: "wrong role",
			response: controlIPCResponse{
				OK:        true,
				Connected: true,
				Role:      "Unknown",
				Inventory: &inventory,
			},
		},
		{
			name: "missing inventory",
			response: controlIPCResponse{
				OK:        true,
				Connected: true,
				Role:      "Client",
			},
		},
		{
			name: "rejected response",
			response: controlIPCResponse{
				Connected: true,
				Role:      "Client",
				Inventory: &inventory,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, action := range []string{
				"add", "edit", "remove",
			} {
				call := func(
					req controlIPCRequest,
				) (controlIPCResponse, error) {
					if req.Action != "ports-list" {
						t.Fatal("unsafe mutation attempted")
					}

					return tc.response, tc.err
				}

				var out bytes.Buffer

				livePortMenuChange(
					bufio.NewScanner(
						strings.NewReader("\n"),
					),
					&out, call, action,
				)

				if !strings.Contains(
					out.String(),
					"No changes applied.",
				) {
					t.Fatal("missing protection message")
				}
			}
		})
	}
}

func TestLivePortMenuLastPortProtection(t *testing.T) {
	call := func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		if req.Action != "ports-list" {
			t.Fatal("last port mutation attempted")
		}

		return controlIPCResponse{
			OK:        true,
			Connected: true,
			Role:      "Client",
			Inventory: &managedPortInventory{
				Role:       "Server",
				TunnelPort: 8080,
				Rows: []managedPortRow{
					{
						IranPort:    8443,
						ForeignPort: 8443,
					},
				},
			},
		}, nil
	}

	var out bytes.Buffer

	livePortMenuChange(
		bufio.NewScanner(
			strings.NewReader("\n"),
		),
		&out, call, "remove",
	)

	if !strings.Contains(
		out.String(),
		"Cannot remove the last port.",
	) {
		t.Fatal("last port protection missing")
	}
}

func TestLivePortMenuCorrectLocalRole(t *testing.T) {
	inventory := livePortUXTestInventory()

	for _, role := range []string{"Client", "Server"} {
		var out bytes.Buffer

		livePortCompactInventory(
			&out, inventory, role, true, true,
		)

		if !strings.Contains(
			out.String(),
			"Local role      : "+strings.ToUpper(role),
		) {
			t.Fatal("incorrect local role")
		}

		if strings.Contains(out.String(), "MAPPING 01") {
			t.Fatal("legacy verbose inventory")
		}
	}
}

func TestLivePortMenuUncertainResult(t *testing.T) {
	inventory := livePortUXTestInventory()

	call := func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		if req.Action == "ports-change" {
			return controlIPCResponse{},
				errors.New("connection lost")
		}

		return controlIPCResponse{
			OK:        true,
			Connected: true,
			Role:      "Client",
			Inventory: &inventory,
		}, nil
	}

	var out bytes.Buffer

	livePortMenuChange(
		bufio.NewScanner(
			strings.NewReader("18443\ny\n\n"),
		),
		&out, call, "add",
	)

	if strings.Contains(out.String(), "SUCCESSFULLY") {
		t.Fatal("false success reported")
	}

	for _, expected := range []string{
		"RESULT: NOT CONFIRMED",
		"connection lost",
		"Rollback: NOT INDEPENDENTLY VERIFIED",
		"Press ENTER to return to menu",
	} {
		if !strings.Contains(out.String(), expected) {
			t.Fatal("missing:", expected)
		}
	}
}

func TestLivePortMenuInventoryMismatch(t *testing.T) {
	inventory := livePortUXTestInventory()

	call := func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		return controlIPCResponse{
			OK:        true,
			Connected: true,
			Role:      "Client",
			Inventory: &inventory,
		}, nil
	}

	var out bytes.Buffer

	livePortMenuChange(
		bufio.NewScanner(
			strings.NewReader("18443\ny\n\n"),
		),
		&out, call, "add",
	)

	if strings.Contains(out.String(), "SUCCESSFULLY") {
		t.Fatal("unverified inventory reported as success")
	}

	if !strings.Contains(
		out.String(),
		"Final inventory: NOT VERIFIED",
	) {
		t.Fatal("missing verification warning")
	}
}

func TestLivePortMenuPauseRequiresEnter(t *testing.T) {
	scanner := bufio.NewScanner(
		strings.NewReader("01\ninvalid\n\nNEXT\n"),
	)

	var out bytes.Buffer

	livePortMenuPause(scanner, &out)

	if !scanner.Scan() || scanner.Text() != "NEXT" {
		t.Fatal("pause did not wait for empty input")
	}

	if strings.Count(
		out.String(),
		"Press ENTER to return to menu",
	) != 3 {
		t.Fatal("incorrect pause behavior")
	}
}

func TestLivePortMenuConnectedInventory(t *testing.T) {
	saved := releaseLivePortCall
	defer func() { releaseLivePortCall = saved }()

	inventory := livePortUXTestInventory()
	reads := 0
	localReads := 0

	releaseLivePortCall = func(
		req controlIPCRequest,
	) (controlIPCResponse, error) {
		switch req.Action {
		case "status":
			return controlIPCResponse{
				Version:   1,
				OK:        true,
				Connected: true,
				Role:      "Client",
			}, nil

		case "ports-list":
			reads++

			return controlIPCResponse{
				Version:   1,
				OK:        true,
				Connected: true,
				Role:      "Client",
				Inventory: &inventory,
			}, nil

		default:
			t.Fatal("unexpected mutation")
			return controlIPCResponse{}, nil
		}
	}

	var out bytes.Buffer

	releasePortsMenu(
		bufio.NewScanner(
			strings.NewReader("05\n00\n"),
		),
		&out,
		func() (managedPortInventory, error) {
			localReads++
			return managedPortInventory{}, nil
		},
	)

	if reads != 2 || localReads != 0 {
		t.Fatal("incorrect live inventory refresh")
	}

	for _, expected := range []string{
		"Local role      : CLIENT",
		"Control channel : CONNECTED",
		"Configuration: SYNCHRONIZED",
		"8443",
		"2096",
	} {
		if !strings.Contains(out.String(), expected) {
			t.Fatal("missing:", expected)
		}
	}

	if strings.Contains(out.String(),
		"Local role      : SERVER") {
		t.Fatal("remote role leaked into local UI")
	}
}

func TestLivePortMenuFinalConfirmation(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"short yes", "y\n", true},
		{"full yes", "yes\n", true},
		{"uppercase", "YES\n", true},
		{"mixed case", "YeS\n", true},
		{"whitespace", "  y  \n", true},
		{"short no", "n\n", false},
		{"full no", "no\n", false},
		{"uppercase no", "NO\n", false},
		{"empty", "\n", false},
		{"eof", "", false},
		{"invalid then yes", "invalid\ny\n", true},
		{"invalid then no", "invalid\nno\n", false},
		{"invalid then eof", "invalid\n", false},
		{"old numeric yes", "01\n", false},
		{"old numeric no", "02\n", false},
		{"old apply", "APPLY\n", false},
		{"old remove", "REMOVE\n", false},
	}

	prompts := map[string]string{
		"add":    "Add this port? [y/N]:",
		"edit":   "Apply these changes? [y/N]:",
		"remove": "Remove this port? [y/N]:",
	}

	for _, action := range []string{
		"add", "edit", "remove",
	} {
		for _, tc := range cases {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				var out bytes.Buffer

				got := livePortMenuConfirm(
					bufio.NewScanner(
						strings.NewReader(tc.input),
					),
					&out,
					livePortRequest{Action: action},
				)

				if got != tc.want {
					t.Fatalf(
						"confirmation=%v want=%v",
						got, tc.want,
					)
				}

				text := out.String()

				if !strings.Contains(
					text, prompts[action],
				) {
					t.Fatal("missing confirmation prompt")
				}

				for _, old := range []string{
					"01. Yes",
					"02. No",
					"Select an option:",
				} {
					if strings.Contains(text, old) {
						t.Fatal("legacy menu remains")
					}
				}
			})
		}
	}

	var out bytes.Buffer

	if livePortMenuConfirm(
		bufio.NewScanner(strings.NewReader("yes\n")),
		&out,
		livePortRequest{Action: "unknown"},
	) {
		t.Fatal("unknown operation accepted")
	}
}
