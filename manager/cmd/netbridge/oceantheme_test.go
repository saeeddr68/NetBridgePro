package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestOceanThemeMenu(t *testing.T) {
	cases := []struct {
		input string
		color string
	}{
		{"NETBRIDGE PRO", oceanCyan},
		{"DEVELOPMENT PREVIEW", oceanYellow},
		{version, oceanGreen},
		{"01. Install Tunnel", oceanCyan},
		{"11. Uninstall", oceanRed},
		{"00. Exit", oceanGray},
		{"Select an option: ", oceanGreen},
	}

	for _, tc := range cases {
		result := oceanLine(tc.input)

		if !strings.Contains(result, tc.color) {
			t.Fatalf("missing color for %q", tc.input)
		}

		if !strings.HasSuffix(result, oceanReset) {
			t.Fatalf("missing reset for %q", tc.input)
		}
	}
}

func TestOceanThemePreservesData(t *testing.T) {
	for _, input := range []string{
		"PID: 12345",
		"SHA256: abcdef",
		"Hostname: server",
		"",
	} {
		if oceanLine(input) != input {
			t.Fatalf("data changed: %q", input)
		}
	}
}

func TestOceanWriterContract(t *testing.T) {
	var out bytes.Buffer
	w := oceanWriter{out: &out}
	input := []byte("01. Install Tunnel\nSelect an option: ")

	n, err := w.Write(input)

	if err != nil || n != len(input) {
		t.Fatal("writer contract failed")
	}

	if !strings.Contains(out.String(), oceanCyan) {
		t.Fatal("menu color missing")
	}

	if strings.Count(out.String(), "\n") != 1 {
		t.Fatal("newline changed")
	}
}
