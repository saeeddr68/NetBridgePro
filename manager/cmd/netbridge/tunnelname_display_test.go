package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDecodeInstalledTunnelName(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Iran", "Iran"},
		{"Foreign", "Foreign"},
		{"Tehran 01", "Tehran 01"},
		{"", ""},
		{"../bad", ""},
		{"Iran\n", ""},
		{"Iran\x1b", ""},
		{strings.Repeat("x", 33), ""},
	}

	for _, tc := range cases {
		if got := decodeTunnelName([]byte(tc.input)); got != tc.want {
			t.Fatalf("got %q; want %q", got, tc.want)
		}
	}
}

func TestDecodeInstalledTunnelRole(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`{"role":"server"}`, "server"},
		{`{"role":"client"}`, "client"},
		{`{"role":"iran"}`, ""},
		{`{"role":"unknown"}`, ""},
		{`{}`, ""},
		{`invalid`, ""},
	}

	for _, tc := range cases {
		if got := decodeTunnelRole([]byte(tc.input)); got != tc.want {
			t.Fatalf("got %q; want %q", got, tc.want)
		}
	}
}

func TestInstalledTunnelIdentityDisplay(t *testing.T) {
	oldName := installedTunnelName
	oldRole := installedTunnelRole

	defer func() {
		installedTunnelName = oldName
		installedTunnelRole = oldRole
	}()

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
		installedTunnelName = func() string {
			return tc.name
		}

		installedTunnelRole = func() string {
			return tc.role
		}

		var out bytes.Buffer

		showInstalledTunnelIdentity(&out)

		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("missing %q in %q", tc.want, out.String())
		}
	}

	installedTunnelRole = func() string {
		return ""
	}

	var out bytes.Buffer
	showInstalledTunnelIdentity(&out)

	if out.Len() != 0 {
		t.Fatal("identity displayed without installed role")
	}
}
