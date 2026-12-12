package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegratedMenuNavigation(t *testing.T) {
	var out bytes.Buffer

	installationMenu(
		bufio.NewScanner(
			strings.NewReader("99\n03\n00\n00\n"),
		),
		&out,
	)

	for _, label := range []string{
		"01. Install as Server",
		"02. Install as Client",
		"03. Advanced Installation",
		"ADVANCED INSTALLATION",
		"Invalid option",
	} {
		if !strings.Contains(out.String(), label) {
			t.Fatalf("missing output: %s", label)
		}
	}
}

func TestIntegratedMenuBothRoles(t *testing.T) {
	for _, role := range []string{"iran", "foreign"} {
		t.Run(role, func(t *testing.T) {
			r := nativeStageFixture(t, role)

			choice := "04"
			if role == "foreign" {
				choice = "05"
			}

			input := strings.Join([]string{
				"03",
				choice,
				r.PackagePath,
				r.KeyPath,
				r.Destination,
				"y",
				"00",
				"00",
				"",
			}, "\n")

			var out bytes.Buffer

			installationMenu(
				bufio.NewScanner(strings.NewReader(input)),
				&out,
			)

			if !strings.Contains(
				out.String(), "Connection files prepared.",
			) {
				t.Fatal(out.String())
			}

			if _, err := os.Stat(filepath.Join(
				r.Destination, "STAGING-ONLY.txt",
			)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIntegratedMenuCancel(t *testing.T) {
	r := nativeStageFixture(t, "iran")

	input := strings.Join([]string{
		"03",
		"04",
		r.PackagePath,
		r.KeyPath,
		r.Destination,
		"n",
		"00",
		"00",
		"",
	}, "\n")

	var out bytes.Buffer

	installationMenu(
		bufio.NewScanner(strings.NewReader(input)),
		&out,
	)

	if _, err := os.Lstat(r.Destination); !os.IsNotExist(err) {
		t.Fatal("cancelled installation created files")
	}
}

func TestIntegratedMenuEOF(t *testing.T) {
	var out bytes.Buffer

	installationMenu(
		bufio.NewScanner(strings.NewReader("")),
		&out,
	)
}
