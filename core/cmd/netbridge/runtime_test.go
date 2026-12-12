package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"netbridgepro/internal/mvpconfig"
)

func testMVPConfig(t *testing.T) string {
	t.Helper()

	cfg := mvpconfig.Config{
		Role:      "server",
		Transport: "tcp-tls",
		Listen:    "127.0.0.1:8443",
		TLS: mvpconfig.TLSConfig{
			CAFile:   "ca.pem",
			CertFile: "server.pem",
			KeyFile:  "server.key",
		},
		Nodes: []mvpconfig.Node{
			{
				ID:          "node-01",
				Enabled:     true,
				Fingerprint: strings.Repeat("a", 64),
			},
		},
		Mappings: []mvpconfig.Mapping{
			{
				Name:     "test-tcp",
				NodeID:   "node-01",
				Protocol: "tcp",
				Listen:   ":20001",
				Target:   "127.0.0.1:443",
			},
		},
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "server.json")

	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestMVPCLI(t *testing.T) {
	path := testMVPConfig(t)

	tests := []struct {
		name    string
		command string
		args    []string
		want    int
	}{
		{"server help", "server", []string{"--help"}, 0},
		{"client help", "client", []string{"--help"}, 0},
		{"missing config", "server", nil, 2},
		{"unknown flag", "client", []string{"--bad"}, 2},
		{"missing file", "server",
			[]string{"--config", "missing.json"}, 1},
		{"validate MVP", "validate-mvp",
			[]string{"--config", path}, 0},
		{"role mismatch", "client",
			[]string{"--config", path}, 1},
		{"missing TLS files", "server",
			[]string{"--config", path}, 1},
		{"extra argument", "server",
			[]string{"--config", path, "extra"}, 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer

			got := runMVP(
				context.Background(),
				tt.command,
				tt.args,
				&out,
				&errOut,
			)

			if got != tt.want {
				t.Fatalf(
					"exit=%d want=%d output=%s error=%s",
					got, tt.want, out.String(), errOut.String(),
				)
			}
		})
	}
}

func TestMVPCommandRouting(t *testing.T) {
	for _, command := range []string{
		"server", "client", "validate-mvp",
	} {
		var out, errOut bytes.Buffer

		if got := run(
			[]string{command, "--help"},
			&out,
			&errOut,
		); got != 0 {
			t.Fatalf("%s help returned %d", command, got)
		}
	}
}
