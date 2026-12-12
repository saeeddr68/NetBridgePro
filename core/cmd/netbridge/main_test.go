package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		code     int
		contains string
	}{
		{"empty", nil, 0, "Usage:"},
		{"help", []string{"help"}, 0, "Commands:"},
		{"help flag", []string{"--help"}, 0, "Commands:"},
		{"version", []string{"version"}, 0, version},
		{"version flag", []string{"--version"}, 0, version},
		{"unknown", []string{"unknown"}, 2, "Unknown command"},
		{"server", []string{"server"}, 2, "Usage:"},
		{"client", []string{"client"}, 2, "Usage:"},
		{"missing config", []string{"validate"}, 2, "Usage:"},
		{"bad flag", []string{"validate", "--bad"}, 2, "flag"},
		{"missing file", []string{"validate", "--config", "missing.json"}, 1, "Configuration error"},
		{"validate help", []string{"validate", "--help"}, 0, "config"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(tc.args, &out, &errOut)

			if code != tc.code {
				t.Fatalf("exit code %d, want %d", code, tc.code)
			}

			combined := out.String() + errOut.String()
			if !strings.Contains(combined, tc.contains) {
				t.Fatalf("unexpected output: %s", combined)
			}
		})
	}
}

func TestValidateConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	raw := `{
        "role":"server",
        "listen":":8443",
        "pool_size":8,
        "mappings":[{
            "name":"web",
            "protocol":"tcp",
            "listen":":8080",
            "target":"127.0.0.1:8080"
        }]
    }`

	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer

	code := run(
		[]string{"validate", "--config", path},
		&out,
		&errOut,
	)

	if code != 0 {
		t.Fatal(errOut.String())
	}

	if !strings.Contains(out.String(), "Configuration valid") {
		t.Fatal(out.String())
	}
}
