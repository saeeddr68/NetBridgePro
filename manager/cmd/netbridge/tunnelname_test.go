package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestTunnelNamePrompt(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"Iran\n", "Iran", true},
		{"Foreign\n", "Foreign", true},
		{"  Tehran  \n", "Tehran", true},
		{"../bad\nIran\n", "Iran", true},
		{"\n", "", true},
		{"", "", false},
		{"../bad\n", "", false},
	}

	for _, tc := range cases {
		var out bytes.Buffer
		scanner := bufio.NewScanner(strings.NewReader(tc.input))

		name, ok := promptTunnelName(scanner, &out)

		if name != tc.want || ok != tc.ok {
			t.Fatalf("input %q: got %q/%v; want %q/%v",
				tc.input, name, ok, tc.want, tc.ok)
		}

		if !strings.Contains(out.String(), "Tunnel name") {
			t.Fatal("name prompt missing")
		}
	}
}

func TestTunnelNameValidation(t *testing.T) {
	valid := []string{
		"Iran",
		"Foreign",
		"Tehran 01",
		"Germany-01",
		"Node_02",
		"\u0627\u06cc\u0631\u0627\u0646",
		strings.Repeat("a", 32),
	}

	for _, name := range valid {
		if err := validateTunnelName(name); err != nil {
			t.Fatalf("valid name rejected: %q: %v", name, err)
		}
	}

	invalid := []string{
		"",
		" ",
		" Iran",
		"Iran ",
		"../Iran",
		"Iran/Foreign",
		"Iran\nForeign",
		"Iran\rForeign",
		"Iran\x00",
		"\x1b[31mIran",
		"Iran\u202e",
		strings.Repeat("a", 33),
		string([]byte{0xff}),
	}

	for _, name := range invalid {
		if validateTunnelName(name) == nil {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
}

func TestTunnelRoleDisplay(t *testing.T) {
	cases := []struct {
		role string
		name string
		want string
	}{
		{"server", "Iran", "SERVER (Iran)"},
		{"client", "Foreign", "CLIENT (Foreign)"},
		{"server", "Foreign", "SERVER (Foreign)"},
		{"client", "Iran", "CLIENT (Iran)"},
		{"server", "", "SERVER"},
		{"client", "../bad", "CLIENT"},
	}

	for _, tc := range cases {
		if got := formatTunnelRole(tc.role, tc.name); got != tc.want {
			t.Fatalf("got %q; want %q", got, tc.want)
		}
	}
}
