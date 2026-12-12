package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverUnits(t *testing.T) {
	run := func(name string, args ...string) (string, error) {
		if args[1] == "netbridge-production.service" {
			return "loaded\n", nil
		}
		return "not-found\n", nil
	}

	units := discoverUnits(run)

	if len(units) != 1 ||
		units[0] != "netbridge-production.service" {
		t.Fatal("unexpected service discovery:", units)
	}
}

func TestFileDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core")

	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}

	hash, err := fileDigest(path)

	if err != nil {
		t.Fatal(err)
	}

	expected := "ba7816bf8f01cfea414140de5dae2223" +
		"b00361a396177a9cb410ff61f20015ad"

	if hash != expected {
		t.Fatal("unexpected digest:", hash)
	}
}

func TestServiceConfirmation(t *testing.T) {
	for _, tc := range []struct {
		input    string
		expected int
	}{
		{"1\n03\nNO\n", 0},
		{"1\n03\nRESTART\n", 1},
		{"1\n02\nSTOP\n", 1},
		{"1\n02\n", 0},
		{"0\n", 0},
		{"1\n01\nSTART\n", 1},
		{"\u06F1\n\u06F0\u06F3\nRESTART\n", 1},
	} {
		t.Run(tc.input, func(t *testing.T) {
			calls := 0

			run := func(name string, args ...string) (string, error) {
				if name != "systemctl" {
					return "", fmt.Errorf("unexpected command")
				}

				switch args[0] {
				case "show":
					if args[1] == "netbridge.service" {
						return "loaded\n", nil
					}
					return "not-found\n", nil

				case "start", "stop", "restart":
					if args[1] != "netbridge.service" {
						t.Fatal("unexpected service")
					}
					calls++
					return "", nil
				}

				return "", fmt.Errorf("unexpected action")
			}

			var out bytes.Buffer

			manageService(
				bufio.NewScanner(strings.NewReader(tc.input)),
				&out,
				run,
			)

			if calls != tc.expected {
				t.Fatalf("calls=%d expected=%d", calls, tc.expected)
			}
		})
	}
}
