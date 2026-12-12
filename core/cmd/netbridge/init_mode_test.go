package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"netbridgepro/internal/mvpconfig"
)

func TestInitRuntimeModes(t *testing.T) {
	cases := []struct {
		name string
		mode string
		want string
	}{
		{"default", "", mvpconfig.ModeLegacy},
		{"legacy", "legacy", mvpconfig.ModeLegacy},
		{"mux", "mux", mvpconfig.ModeMux},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "deployment")

			args := []string{
				"--server-ip", "192.0.2.10",
				"--tunnel-port", "7070",
				"--listen-port", "8443",
				"--target-port", "443",
				"--output", dir,
			}

			if tc.mode != "" {
				args = append(args, "--mode", tc.mode)
			}

			var out, errOut bytes.Buffer

			if code := runInit(args, &out, &errOut); code != 0 {
				t.Fatalf("init failed: %d %s", code, errOut.String())
			}

			configs := make(map[string]*mvpconfig.Config)

			for _, role := range []string{"iran", "foreign"} {
				cfg, err := mvpconfig.Load(
					filepath.Join(dir, role, "config.json"),
				)

				if err != nil {
					t.Fatal(err)
				}

				if cfg.EffectiveMode() != tc.want {
					t.Fatalf("%s: got %s want %s",
						role, cfg.EffectiveMode(), tc.want)
				}

				configs[role] = cfg

				for _, name := range []string{
					"ca.crt", "node.crt", "node.key",
				} {
					if _, err := os.Stat(
						filepath.Join(dir, role, name),
					); err != nil {
						t.Fatal(err)
					}
				}
			}

			server := configs["iran"]
			client := configs["foreign"]

			if server.Role != "server" || client.Role != "client" {
				t.Fatal("incorrect roles")
			}

			if server.Nodes[0].ID != client.NodeID {
				t.Fatal("node identity mismatch")
			}

			if server.Mappings[0].Target != client.Mappings[0].Target {
				t.Fatal("mapping mismatch")
			}
		})
	}
}

func TestInitRejectInvalidRuntimeMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deployment")

	var out, errOut bytes.Buffer

	code := runInit([]string{
		"--server-ip", "192.0.2.10",
		"--output", dir,
		"--mode", "invalid",
	}, &out, &errOut)

	if code != 2 {
		t.Fatalf("expected exit 2, got %d", code)
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid mode created deployment")
	}
}

func TestInitMuxNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "preserve.txt")

	if err := os.WriteFile(marker, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer

	code := runInit([]string{
		"--server-ip", "192.0.2.10",
		"--output", dir,
		"--mode", "mux",
	}, &out, &errOut)

	if code == 0 {
		t.Fatal("existing deployment accepted")
	}

	data, err := os.ReadFile(marker)

	if err != nil || string(data) != "preserve" {
		t.Fatal("existing data was modified")
	}
}
