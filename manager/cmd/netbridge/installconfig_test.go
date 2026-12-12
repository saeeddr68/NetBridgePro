package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func sampleNativeConfig(role string) []byte {
	return []byte(`{
        "role":"` + role + `",
        "transport":"tcp-tls",
        "mode":"mux",
        "tls":{
            "ca_file":"old/ca.crt",
            "cert_file":"old/node.crt",
            "key_file":"old/node.key",
            "server_name":"test.example",
            "server_fingerprint":"test-fingerprint"
        },
        "mappings":[
            {
                "name":"test",
                "protocol":"tcp",
                "target":"127.0.0.1:443"
            }
        ]
    }`)
}

func TestPrepareNativeConfig(t *testing.T) {
	for _, tc := range []struct {
		role     string
		expected string
	}{
		{"iran", "server"},
		{"foreign", "client"},
	} {
		t.Run(tc.role, func(t *testing.T) {
			data, err := prepareNativeConfig(
				sampleNativeConfig(tc.expected),
				tc.role,
			)
			if err != nil {
				t.Fatal(err)
			}

			var config struct {
				Role     string              `json:"role"`
				TLS      map[string]string   `json:"tls"`
				Mappings []map[string]string `json:"mappings"`
			}

			if err := json.Unmarshal(data, &config); err != nil {
				t.Fatal(err)
			}

			if config.Role != tc.expected {
				t.Fatal("role changed")
			}

			for field, want := range map[string]string{
				"ca_file":            "/etc/netbridge/ca.crt",
				"cert_file":          "/etc/netbridge/node.crt",
				"key_file":           "/etc/netbridge/node.key",
				"server_name":        "test.example",
				"server_fingerprint": "test-fingerprint",
			} {
				if config.TLS[field] != want {
					t.Fatalf("invalid TLS field: %s", field)
				}
			}

			if len(config.Mappings) != 1 ||
				config.Mappings[0]["target"] != "127.0.0.1:443" {
				t.Fatal("mapping changed")
			}
		})
	}
}

func TestNativeConfigRejections(t *testing.T) {
	valid := string(sampleNativeConfig("server"))

	for _, tc := range []struct {
		name string
		data string
		role string
	}{
		{"wrong-role", valid, "foreign"},
		{"invalid-role", valid, "invalid"},
		{"invalid-json", "{", "iran"},
		{"null-config", "null", "iran"},
		{"trailing-json", valid + "{}", "iran"},
		{"legacy-mode",
			strings.Replace(valid, `"mux"`, `"legacy"`, 1),
			"iran"},
		{"wrong-transport",
			strings.Replace(valid, `"tcp-tls"`, `"udp"`, 1),
			"iran"},
		{"missing-tls",
			`{"role":"server","mode":"mux","transport":"tcp-tls"}`,
			"iran"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := prepareNativeConfig(
				[]byte(tc.data), tc.role,
			); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestNativeUnit(t *testing.T) {
	for _, tc := range []struct {
		role    string
		command string
	}{
		{"iran", "server"},
		{"foreign", "client"},
	} {
		unit, err := nativeUnit(tc.role)
		if err != nil {
			t.Fatal(err)
		}

		for _, want := range []string{
			"ExecStart=/usr/local/bin/netbridge-core " +
				tc.command + " --config /etc/netbridge/config.json",
			"ExecStartPre=/usr/local/bin/netbridge-core validate-mvp",
			"NoNewPrivileges=true",
			"UMask=0077",
			"Restart=on-failure",
		} {
			if !strings.Contains(string(unit), want) {
				t.Fatal("missing unit setting:", want)
			}
		}
	}

	if _, err := nativeUnit("invalid"); err == nil {
		t.Fatal("invalid unit role accepted")
	}
}
