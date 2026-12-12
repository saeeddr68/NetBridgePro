package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestUniversalUninstallConfirmation(t *testing.T) {
	oldScan := universalScan
	oldRemove := universalRemove

	defer func() {
		universalScan = oldScan
		universalRemove = oldRemove
	}()

	universalScan = func(io.Writer) error {
		return nil
	}

	cases := []struct {
		input string
		scan  bool
		want  bool
	}{
		{"\n", false, false},
		{"", false, false},
		{"n\n", false, false},
		{"N\n", false, false},
		{"No\n", false, false},
		{"NO\n", false, false},
		{"y\n", false, true},
		{"Y\n", false, true},
		{"Yes\n", false, true},
		{"YES\n", false, true},
		{" yes \n", false, true},
		{"invalid\nYes\n", false, true},
		{"invalid\nNo\n", false, false},
		{"invalid\n", false, false},
		{"REMOVE NETBRIDGE\n", false, false},
		{"Yes\n", true, false},
	}

	for _, tc := range cases {
		calls := 0

		universalRemove = func(io.Writer) error {
			calls++
			return nil
		}

		var out bytes.Buffer

		got := universalUninstallMenu(
			bufio.NewScanner(strings.NewReader(tc.input)),
			&out,
			tc.scan,
		)

		if got != tc.want {
			t.Fatalf("unexpected result for %q", tc.input)
		}

		expectedCalls := 0

		if tc.want {
			expectedCalls = 1
		}

		if calls != expectedCalls {
			t.Fatalf(
				"input %q: mutation calls=%d want=%d",
				tc.input, calls, expectedCalls,
			)
		}
	}
}
