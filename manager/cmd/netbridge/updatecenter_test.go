package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestUpdateCenterRoutes(t *testing.T) {
	cases := []struct {
		input    string
		expected updateCenterAction
	}{
		{"01", updateCoreOnline},
		{"02", updateCoreOffline},
		{"03", updateManagerOnline},
		{"04", updateManagerOffline},
		{"1", updateCoreOnline},
		{"2", updateCoreOffline},
		{"3", updateManagerOnline},
		{"4", updateManagerOffline},
		{"\u06f0\u06f1", updateCoreOnline},
		{"\u06f0\u06f2", updateCoreOffline},
		{"\u06f0\u06f3", updateManagerOnline},
		{"\u06f0\u06f4", updateManagerOffline},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			var out bytes.Buffer
			calls := 0

			backend := updateCenterBackend{
				Prepare: func(
					action updateCenterAction,
					scanner *bufio.Scanner,
					out io.Writer,
				) error {
					calls++
					if action != tc.expected {
						t.Fatal("incorrect action", action)
					}
					return nil
				},
			}

			updateCenterMenu(
				bufio.NewScanner(strings.NewReader(tc.input+"\n00\n")),
				&out,
				backend,
			)

			if calls != 1 {
				t.Fatal("incorrect route count")
			}
		})
	}
}

func TestUpdateCenterInventoryRollback(t *testing.T) {
	var out bytes.Buffer
	versions, rollbacks := 0, 0

	backend := updateCenterBackend{
		Versions: func(io.Writer) error {
			versions++
			return nil
		},
		Rollback: func(*bufio.Scanner, io.Writer) error {
			rollbacks++
			return nil
		},
	}

	updateCenterMenu(
		bufio.NewScanner(strings.NewReader("05\n06\n00\n")),
		&out,
		backend,
	)

	if versions != 1 || rollbacks != 1 {
		t.Fatal("incorrect backend routing")
	}
}

func TestUpdateCenterDisabled(t *testing.T) {
	var out bytes.Buffer

	updateCenterMenu(
		bufio.NewScanner(strings.NewReader("01\n02\n03\n04\n06\n00\n")),
		&out,
		updateCenterBackend{},
	)

	if strings.Count(out.String(), "Update installation is disabled.") != 4 {
		t.Fatal("update safety guard failed")
	}

	if !strings.Contains(out.String(), "Automatic rollback is not enabled.") {
		t.Fatal("rollback safety guard failed")
	}
}
