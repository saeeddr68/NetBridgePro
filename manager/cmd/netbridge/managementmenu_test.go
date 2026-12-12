package main

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func managedMenuFixture() quickServiceHealth {
	return quickServiceHealth{
		ActiveState:   "active",
		SubState:      "running",
		MainPID:       123,
		NRestarts:     0,
		UnitFileState: "enabled",
	}
}

func TestManagedMenuActions(t *testing.T) {
	cases := []struct {
		input  string
		action tunnelAction
	}{
		{"01\nSTART\n00\n", tunnelStart},
		{"02\nSTOP\n00\n", tunnelStop},
		{"02\n stop \n00\n", tunnelStop},
		{"04\nEnAbLe\n00\n", tunnelEnable},
		{"03\nRESTART\n00\n", tunnelRestart},
		{"04\nENABLE\n00\n", tunnelEnable},
		{"05\nDISABLE\n00\n", tunnelDisable},
		{"\u06f0\u06f1\nSTART\n00\n", tunnelStart},
	}

	for _, tc := range cases {
		t.Run(string(tc.action), func(t *testing.T) {
			var out bytes.Buffer
			calls := 0

			backend := managementBackend{
				status: func() (quickServiceHealth, error) {
					return managedMenuFixture(), nil
				},

				action: func(
					action tunnelAction,
				) (quickServiceHealth, error) {
					calls++

					if action != tc.action {
						t.Fatal("wrong management action")
					}

					return managedMenuFixture(), nil
				},

				logs: func() (string, error) {
					return "test logs", nil
				},
			}

			managementMenu(
				bufio.NewScanner(
					strings.NewReader(tc.input),
				),
				&out,
				backend,
			)

			if calls != 1 {
				t.Fatal("unexpected action count")
			}

			if !strings.Contains(
				out.String(),
				"Operation completed successfully.",
			) {
				t.Fatal("success message missing")
			}
		})
	}
}

func TestManagedMenuCancel(t *testing.T) {
	var out bytes.Buffer
	calls := 0

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			return managedMenuFixture(), nil
		},

		action: func(
			tunnelAction,
		) (quickServiceHealth, error) {
			calls++
			return managedMenuFixture(), nil
		},

		logs: func() (string, error) {
			return "", nil
		},
	}

	managementMenu(
		bufio.NewScanner(
			strings.NewReader("02\nCANCEL\n00\n"),
		),
		&out,
		backend,
	)

	if calls != 0 {
		t.Fatal("cancelled action executed")
	}

	if !strings.Contains(
		out.String(), "Operation cancelled.",
	) {
		t.Fatal("cancellation message missing")
	}
}

func TestManagedMenuLogsAndRefresh(t *testing.T) {
	var out bytes.Buffer
	logs := 0
	reads := 0

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			reads++
			return managedMenuFixture(), nil
		},

		action: func(
			tunnelAction,
		) (quickServiceHealth, error) {
			t.Fatal("unexpected service mutation")
			return quickServiceHealth{}, nil
		},

		logs: func() (string, error) {
			logs++
			return "LAB LOG ENTRY", nil
		},
	}

	managementMenu(
		bufio.NewScanner(
			strings.NewReader("06\n07\n00\n"),
		),
		&out,
		backend,
	)

	if logs != 1 || reads != 3 {
		t.Fatal("unexpected read count")
	}

	if !strings.Contains(
		out.String(), "LAB LOG ENTRY",
	) {
		t.Fatal("logs not displayed")
	}
}

func TestManagedMenuFailure(t *testing.T) {
	var out bytes.Buffer

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			return managedMenuFixture(), nil
		},

		action: func(
			tunnelAction,
		) (quickServiceHealth, error) {
			return quickServiceHealth{},
				fmt.Errorf("injected failure")
		},

		logs: func() (string, error) {
			return "", nil
		},
	}

	managementMenu(
		bufio.NewScanner(
			strings.NewReader("03\nRESTART\n00\n"),
		),
		&out,
		backend,
	)

	if strings.Contains(
		out.String(),
		"Operation completed successfully.",
	) {
		t.Fatal("false success reported")
	}

	if !strings.Contains(
		out.String(), "Operation not verified:",
	) {
		t.Fatal("failure warning missing")
	}
}

func TestManagedMenuEOF(t *testing.T) {
	var out bytes.Buffer

	backend := managementBackend{
		status: func() (quickServiceHealth, error) {
			return managedMenuFixture(), nil
		},

		action: func(
			tunnelAction,
		) (quickServiceHealth, error) {
			t.Fatal("unexpected action after EOF")
			return quickServiceHealth{}, nil
		},

		logs: func() (string, error) {
			return "", nil
		},
	}

	managementMenu(
		bufio.NewScanner(
			strings.NewReader("03\n"),
		),
		&out,
		backend,
	)
}
