package config

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Role     string    `json:"role"`
	Listen   string    `json:"listen,omitempty"`
	Remote   string    `json:"remote,omitempty"`
	PoolSize int       `json:"pool_size"`
	Mappings []Mapping `json:"mappings"`
}

type Mapping struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Listen   string `json:"listen"`
	Target   string `json:"target"`
}

func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return Decode(f)
}

func Decode(r io.Reader) (*Config, error) {
	var c Config

	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&c); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing data")
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}

	return &c, nil
}

func validateAddress(addr string, allowEmptyHost bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid address %q", addr)
	}

	if host == "" && !allowEmptyHost {
		return fmt.Errorf("host is required")
	}

	if strings.ContainsAny(host, " \t\r\n/\\") {
		return fmt.Errorf("invalid host")
	}

	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("invalid port")
	}

	return nil
}

func (c *Config) Validate() error {
	switch c.Role {
	case "server":
		if err := validateAddress(c.Listen, true); err != nil {
			return fmt.Errorf("server listen: %w", err)
		}
		if c.Remote != "" {
			return fmt.Errorf("server cannot define remote")
		}

	case "client":
		if err := validateAddress(c.Remote, false); err != nil {
			return fmt.Errorf("client remote: %w", err)
		}
		if c.Listen != "" {
			return fmt.Errorf("client cannot define listen")
		}

	default:
		return fmt.Errorf("role must be server or client")
	}

	if c.PoolSize < 1 || c.PoolSize > 64 {
		return fmt.Errorf("pool_size must be between 1 and 64")
	}

	if len(c.Mappings) == 0 || len(c.Mappings) > 256 {
		return fmt.Errorf("mapping count must be between 1 and 256")
	}

	names := make(map[string]bool)
	listeners := make(map[string]bool)

	for _, m := range c.Mappings {
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("mapping name is required")
		}

		if names[m.Name] {
			return fmt.Errorf("duplicate mapping name: %s", m.Name)
		}
		names[m.Name] = true

		if m.Protocol != "tcp" && m.Protocol != "udp" {
			return fmt.Errorf("invalid protocol: %s", m.Protocol)
		}

		if err := validateAddress(m.Listen, true); err != nil {
			return fmt.Errorf("mapping %s listen: %w", m.Name, err)
		}

		if err := validateAddress(m.Target, false); err != nil {
			return fmt.Errorf("mapping %s target: %w", m.Name, err)
		}

		key := m.Protocol + "|" + m.Listen
		if listeners[key] {
			return fmt.Errorf("duplicate mapping listener: %s", key)
		}
		listeners[key] = true

		if c.Role == "server" && m.Protocol == "tcp" && m.Listen == c.Listen {
			return fmt.Errorf("mapping conflicts with tunnel listener")
		}
	}

	return nil
}
