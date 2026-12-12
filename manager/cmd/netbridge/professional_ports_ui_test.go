package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestProfessionalPortTestNavigation(t *testing.T) {
	var out bytes.Buffer

	reader := func() (managedPortInventory, error) {
		return managedPortInventory{
			Role:       "Server",
			TunnelPort: 8080,
			Rows: []managedPortRow{
				{
					ForeignPort:   8443,
					ListenAddress: "127.0.0.1:8443",
				},
			},
		}, nil
	}

	rc363TestPorts(
		bufio.NewScanner(
			strings.NewReader("02\n00\n00\n")),
		&out,
		reader,
	)

	for _, expected := range []string{
		"TEST PORTS",
		"TEST SINGLE PORT",
		"Client port 8443",
		"Select a port:",
		"00. Back",
	} {
		if !strings.Contains(out.String(), expected) {
			t.Fatalf("missing output: %s", expected)
		}
	}

	if strings.Contains(out.String(), "PORT TEST RESULTS") {
		t.Fatal("back unexpectedly executed a port test")
	}
}

func TestProfessionalPortEmptyInput(t *testing.T) {
	var out bytes.Buffer

	rc363TestPorts(
		bufio.NewScanner(
			strings.NewReader("\n00\n")),
		&out,
		func() (managedPortInventory, error) {
			return managedPortInventory{
				Role:       "Client",
				TunnelPort: 8080,
			}, nil
		},
	)

	if strings.Contains(out.String(), "Invalid option") {
		t.Fatal("empty input reported as invalid")
	}
}
