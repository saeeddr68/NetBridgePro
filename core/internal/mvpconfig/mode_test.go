package mvpconfig

import (
	"strings"
	"testing"
)

func runtimeModeTestConfig() Config {
	return Config{
		Role:      "client",
		Transport: "tcp-tls",
		Remote:    "127.0.0.1:8443",
		NodeID:    "node-01",
		TLS: TLSConfig{
			CAFile:            "ca.crt",
			CertFile:          "node.crt",
			KeyFile:           "node.key",
			ServerName:        "server.example.test",
			ServerFingerprint: strings.Repeat("a", 64),
		},
		Mappings: []Mapping{
			{
				Name:     "tcp-main",
				NodeID:   "node-01",
				Protocol: "tcp",
				Target:   "127.0.0.1:9090",
			},
		},
	}
}

func TestRuntimeModeValidation(t *testing.T) {
	cases := []struct {
		name     string
		mode     string
		protocol string
		expected string
		valid    bool
	}{
		{"default", "", "tcp", ModeLegacy, true},
		{"legacy", "legacy", "tcp", ModeLegacy, true},
		{"mux", "mux", "tcp", ModeMux, true},
		{"unknown", "unknown", "tcp", "", false},
		{"uppercase", "MUX", "tcp", "", false},
		{"whitespace", " mux ", "tcp", "", false},
		{"legacy-udp", "legacy", "udp", ModeLegacy, true},
		{"mux-udp", "mux", "udp", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := runtimeModeTestConfig()
			cfg.Mode = tc.mode
			cfg.Mappings[0].Protocol = tc.protocol

			err := cfg.Validate()

			if !tc.valid {
				if err == nil {
					t.Fatal("invalid configuration accepted")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if cfg.EffectiveMode() != tc.expected {
				t.Fatal("incorrect effective mode")
			}
		})
	}
}
