package mvpconfig

import (
	"strings"
	"testing"
)

func validServer() Config {
	return Config{
		Role:      "server",
		Transport: "tcp-tls",
		Listen:    ":8443",
		TLS: TLSConfig{
			CAFile:   "ca.pem",
			CertFile: "server.pem",
			KeyFile:  "server.key",
		},
		Nodes: []Node{
			{
				ID:          "germany-01",
				Enabled:     true,
				Fingerprint: strings.Repeat("a", 64),
			},
			{
				ID:          "finland-01",
				Enabled:     true,
				Fingerprint: strings.Repeat("b", 64),
			},
		},
		Mappings: []Mapping{
			{
				Name:     "germany-tcp",
				NodeID:   "germany-01",
				Protocol: "tcp",
				Listen:   ":20001",
				Target:   "127.0.0.1:443",
			},
			{
				Name:     "finland-udp",
				NodeID:   "finland-01",
				Protocol: "udp",
				Listen:   ":20002",
				Target:   "[::1]:443",
			},
		},
	}
}

func TestValidMultiClient(t *testing.T) {
	c := validServer()

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRejectedConfigurations(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"role", func(c *Config) {
			c.Role = "invalid"
		}},
		{"transport", func(c *Config) {
			c.Transport = "unknown"
		}},
		{"duplicate node", func(c *Config) {
			c.Nodes[1].ID = c.Nodes[0].ID
		}},
		{"duplicate fingerprint", func(c *Config) {
			c.Nodes[1].Fingerprint =
				strings.ToUpper(c.Nodes[0].Fingerprint)
		}},
		{"invalid fingerprint", func(c *Config) {
			c.Nodes[0].Fingerprint = "invalid"
		}},
		{"unknown node", func(c *Config) {
			c.Mappings[0].NodeID = "unknown"
		}},
		{"invalid protocol", func(c *Config) {
			c.Mappings[0].Protocol = "icmp"
		}},
		{"tunnel conflict", func(c *Config) {
			c.Mappings[0].Listen = "0.0.0.0:8443"
		}},
		{"mapping conflict", func(c *Config) {
			c.Mappings[1].Protocol = "tcp"
			c.Mappings[1].Listen = "0.0.0.0:20001"
		}},
		{"external target", func(c *Config) {
			c.Mappings[0].Target = "192.0.2.1:443"
		}},
		{"missing TLS key", func(c *Config) {
			c.TLS.KeyFile = ""
		}},
		{"duplicate mapping", func(c *Config) {
			c.Mappings[1].Name = c.Mappings[0].Name
		}},
		{"invalid port", func(c *Config) {
			c.Mappings[0].Listen = ":65536"
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validServer()
			tt.change(&c)

			if err := c.Validate(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestClient(t *testing.T) {
	c := validServer()

	c.Role = "client"
	c.Listen = ""
	c.Remote = "192.0.2.10:8443"
	c.NodeID = "germany-01"
	c.Nodes = nil
	c.TLS.ServerName = "server.example.test"
	c.TLS.ServerFingerprint = strings.Repeat("c", 64)
	c.Mappings = c.Mappings[:1]
	c.Mappings[0].Listen = ""

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	c.Mappings[0].Listen = ":20001"

	if err := c.Validate(); err == nil {
		t.Fatal("client listener accepted")
	}
}

func TestDisabledNodeConfiguration(t *testing.T) {
	c := validServer()
	c.Nodes[0].Enabled = false

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTCPAndUDPSamePort(t *testing.T) {
	c := validServer()
	c.Mappings[1].Listen = c.Mappings[0].Listen

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidJSON(t *testing.T) {
	for _, input := range []string{
		"",
		"{",
		`{"unknown":true}`,
		`{} {}`,
		strings.Repeat(" ", MaxConfigSize+1),
	} {
		if _, err := Decode(strings.NewReader(input)); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
}
