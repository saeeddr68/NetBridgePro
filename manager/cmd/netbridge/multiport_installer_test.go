package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMultiPortInstallerRealCore(t *testing.T) {
	core := os.Getenv("NETBRIDGE_MULTIPORT_TEST_CORE")
	if core == "" {
		t.Skip("isolated real Core binary not supplied")
	}

	maximum := make([]int, multiPortLimit)
	for i := range maximum {
		maximum[i] = 10000 + i
	}

	cases := []struct {
		name  string
		ports []int
	}{
		{"single", []int{8443}},
		{"three", []int{8443, 443, 2096}},
		{"maximum", maximum},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := deploymentRequest{
				ServerIP:    "192.0.2.10",
				TunnelPort:  8080,
				PublicPort:  tc.ports[0],
				TargetPort:  tc.ports[0],
				ClientPorts: tc.ports,
				Output:      filepath.Join(t.TempDir(), "pair"),
			}

			runner := func(
				name string, args ...string,
			) (string, error) {
				data, err := exec.Command(
					name, args...,
				).CombinedOutput()

				return string(data), err
			}

			if err := generatePair(
				core, request, runner,
			); err != nil {
				t.Fatal(err)
			}

			for _, role := range []string{
				"iran", "foreign",
			} {
				dir := filepath.Join(
					request.Output, role,
				)

				data, err := os.ReadFile(
					filepath.Join(dir, "config.json"),
				)
				if err != nil {
					t.Fatal(err)
				}

				var cfg struct {
					Mappings []multiPortMapping `json:"mappings"`
				}

				if err := json.Unmarshal(
					data, &cfg,
				); err != nil {
					t.Fatal(err)
				}

				if len(cfg.Mappings) != len(tc.ports) {
					t.Fatal("incorrect mapping count")
				}

				for i, port := range tc.ports {
					m := cfg.Mappings[i]

					name := fmt.Sprintf("tcp-%d", port)
					if len(tc.ports) == 1 {
						name = "tcp-main"
					}

					if m.Name != name ||
						m.NodeID != "foreign-01" ||
						m.Protocol != "tcp" ||
						m.Target != fmt.Sprintf(
							"127.0.0.1:%d", port,
						) {
						t.Fatalf("invalid mapping: %+v", m)
					}

					listen := ""
					if role == "iran" {
						listen = fmt.Sprintf(":%d", port)
					}

					if m.Listen != listen {
						t.Fatal("incorrect listener")
					}
				}

				for _, name := range []string{
					"ca.crt", "node.crt", "node.key",
				} {
					info, err := os.Stat(
						filepath.Join(dir, name),
					)
					if err != nil || info.Size() == 0 {
						t.Fatal("missing identity file")
					}
				}
			}

			serverCA, err := os.ReadFile(filepath.Join(
				request.Output, "iran", "ca.crt",
			))
			if err != nil {
				t.Fatal(err)
			}

			clientCA, err := os.ReadFile(filepath.Join(
				request.Output, "foreign", "ca.crt",
			))
			if err != nil {
				t.Fatal(err)
			}

			if string(serverCA) != string(clientCA) {
				t.Fatal("CA mismatch")
			}
		})
	}
}

func TestMultiPortInstallerInvalidRequests(t *testing.T) {
	cases := [][]int{
		{},
		{8443, 8443},
		{8443, 8080},
		{8443, 65536},
		{443, 2096},
	}

	for _, ports := range cases {
		request := deploymentRequest{
			ServerIP:    "192.0.2.10",
			TunnelPort:  8080,
			PublicPort:  8443,
			TargetPort:  8443,
			ClientPorts: ports,
			Output:      filepath.Join(t.TempDir(), "pair"),
		}

		called := false

		runner := func(
			string, ...string,
		) (string, error) {
			called = true
			return "", fmt.Errorf("unexpected execution")
		}

		err := generatePair(
			filepath.Join(t.TempDir(), "core"),
			request,
			runner,
		)

		if err == nil || called {
			t.Fatalf("invalid request accepted: %v", ports)
		}
	}
}
