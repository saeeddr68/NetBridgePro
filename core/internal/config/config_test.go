package config

import (
	"strings"
	"testing"
)

func validConfig() Config {
	return Config{
		Role:     "server",
		Listen:   "0.0.0.0:8443",
		PoolSize: 8,
		Mappings: []Mapping{
			{
				Name:     "service",
				Protocol: "tcp",
				Listen:   "0.0.0.0:8080",
				Target:   "127.0.0.1:8080",
			},
		},
	}
}

func TestValidServer(t *testing.T) {
	c := validConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidClientIPv6(t *testing.T) {
	c := validConfig()
	c.Role = "client"
	c.Listen = ""
	c.Remote = "[2001:db8::1]:8443"

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidConfigs(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Config)
	}{
		{"role", func(c *Config) { c.Role = "unknown" }},
		{"port", func(c *Config) { c.Listen = ":70000" }},
		{"zero port", func(c *Config) { c.Listen = ":0" }},
		{"pool zero", func(c *Config) { c.PoolSize = 0 }},
		{"pool overflow", func(c *Config) { c.PoolSize = 65 }},
		{"protocol", func(c *Config) { c.Mappings[0].Protocol = "http" }},
		{"empty name", func(c *Config) { c.Mappings[0].Name = "" }},
		{"empty target", func(c *Config) { c.Mappings[0].Target = ":80" }},
		{"no mappings", func(c *Config) { c.Mappings = nil }},
		{"server remote", func(c *Config) { c.Remote = "localhost:443" }},
		{"conflict", func(c *Config) { c.Mappings[0].Listen = c.Listen }},
		{"duplicate name", func(c *Config) {
			c.Mappings = append(c.Mappings, c.Mappings[0])
		}},
		{"duplicate listener", func(c *Config) {
			m := c.Mappings[0]
			m.Name = "second"
			c.Mappings = append(c.Mappings, m)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.change(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestUnknownJSONField(t *testing.T) {
	_, err := Decode(strings.NewReader(`{"unknown":true}`))
	if err == nil {
		t.Fatal("expected unknown field error")
	}
}

func TestDecode(t *testing.T) {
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

	if _, err := Decode(strings.NewReader(raw)); err != nil {
		t.Fatal(err)
	}

	if _, err := Decode(strings.NewReader(raw + "{}")); err == nil {
		t.Fatal("expected trailing data error")
	}
}
