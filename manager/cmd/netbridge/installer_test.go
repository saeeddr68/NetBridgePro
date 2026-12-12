package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func validRequest(t *testing.T) deploymentRequest {
	return deploymentRequest{
		ServerIP:   "127.0.0.1",
		TunnelPort: 7071,
		PublicPort: 18443,
		TargetPort: 19090,
		Output:     filepath.Join(t.TempDir(), "pair"),
	}
}

func TestDeploymentValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*deploymentRequest)
	}{
		{"invalid-ip", func(r *deploymentRequest) {
			r.ServerIP = "invalid"
		}},
		{"unspecified-ip", func(r *deploymentRequest) {
			r.ServerIP = "0.0.0.0"
		}},
		{"invalid-port", func(r *deploymentRequest) {
			r.TargetPort = 65536
		}},
		{"zero-port", func(r *deploymentRequest) {
			r.PublicPort = 0
		}},
		{"port-conflict", func(r *deploymentRequest) {
			r.PublicPort = r.TunnelPort
		}},
		{"relative-output", func(r *deploymentRequest) {
			r.Output = "relative"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := validRequest(t)
			tc.modify(&r)

			if r.validate() == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}

	r := validRequest(t)

	if err := r.validate(); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(r.Output, 0700); err != nil {
		t.Fatal(err)
	}

	if r.validate() == nil {
		t.Fatal("existing deployment accepted")
	}
}

func TestGeneratePair(t *testing.T) {
	r := validRequest(t)
	core := filepath.Join(t.TempDir(), "core")
	calls := 0

	run := func(name string, args ...string) (string, error) {
		calls++

		if name != core {
			t.Fatal("wrong executable")
		}

		if calls == 1 {
			want := []string{
				"init",
				"--mode", "mux",
				"--server-ip", "127.0.0.1",
				"--tunnel-port", "7071",
				"--listen-port", "18443",
				"--target-port", "19090",
				"--output", r.Output,
			}

			if !reflect.DeepEqual(args, want) {
				t.Fatalf("unexpected arguments: %v", args)
			}

			for _, role := range []string{"iran", "foreign"} {
				dir := filepath.Join(r.Output, role)

				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}

				for _, file := range []string{
					"config.json", "ca.crt", "node.crt", "node.key",
				} {
					if err := os.WriteFile(
						filepath.Join(dir, file),
						[]byte("test"), 0600,
					); err != nil {
						t.Fatal(err)
					}
				}
			}
		} else if args[0] != "validate-mvp" {
			t.Fatal("unexpected validation command")
		}

		return "ok", nil
	}

	if err := generatePair(core, r, run); err != nil {
		t.Fatal(err)
	}

	if calls != 3 {
		t.Fatalf("unexpected command count: %d", calls)
	}
}

func TestInvalidPairNeverExecutes(t *testing.T) {
	r := validRequest(t)
	r.PublicPort = r.TunnelPort

	run := func(string, ...string) (string, error) {
		t.Fatal("invalid request executed")
		return "", nil
	}

	if generatePair(
		filepath.Join(t.TempDir(), "core"),
		r, run,
	) == nil {
		t.Fatal("invalid request accepted")
	}
}
