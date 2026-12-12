package mvpconfig

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	MaxNodes      = 128
	MaxMappings   = 256
	MaxConfigSize = 1024 * 1024
)

var validID = regexp.MustCompile(
	`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`,
)

type Node struct {
	ID          string `json:"id"`
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint"`
}

type Mapping struct {
	Name     string `json:"name"`
	NodeID   string `json:"node_id"`
	Protocol string `json:"protocol"`
	Listen   string `json:"listen"`
	Target   string `json:"target"`
}

type TLSConfig struct {
	CAFile            string `json:"ca_file"`
	CertFile          string `json:"cert_file"`
	KeyFile           string `json:"key_file"`
	ServerName        string `json:"server_name,omitempty"`
	ServerFingerprint string `json:"server_fingerprint,omitempty"`
}

type Config struct {
	Role      string    `json:"role"`
	Transport string    `json:"transport"`
	Mode      string    `json:"mode,omitempty"`
	Listen    string    `json:"listen,omitempty"`
	Remote    string    `json:"remote,omitempty"`
	NodeID    string    `json:"node_id,omitempty"`
	TLS       TLSConfig `json:"tls"`
	Nodes     []Node    `json:"nodes,omitempty"`
	Mappings  []Mapping `json:"mappings"`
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
	data, err := io.ReadAll(
		io.LimitReader(r, MaxConfigSize+1),
	)
	if err != nil {
		return nil, err
	}

	if len(data) > MaxConfigSize {
		return nil, fmt.Errorf("configuration too large")
	}

	var c Config

	d := json.NewDecoder(
		strings.NewReader(string(data)),
	)
	d.DisallowUnknownFields()

	if err := d.Decode(&c); err != nil {
		return nil, err
	}

	var extra any

	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing data")
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}

	return &c, nil
}

func fingerprintValid(value string) bool {
	if len(value) != 64 {
		return false
	}

	_, err := hex.DecodeString(value)
	return err == nil
}

func address(value string, allowEmpty bool) (
	string, int, error,
) {
	host, port, err := net.SplitHostPort(value)

	if err != nil {
		return "", 0, err
	}

	if host == "" && !allowEmpty {
		return "", 0, fmt.Errorf("host required")
	}

	if strings.ContainsAny(host, " \t\r\n/\\") {
		return "", 0, fmt.Errorf("invalid host")
	}

	n, err := strconv.Atoi(port)

	if err != nil || n < 1 || n > 65535 {
		return "", 0, fmt.Errorf("invalid port")
	}

	return host, n, nil
}

func validateTarget(value string) error {
	host, _, err := address(value, false)

	if err != nil {
		return err
	}

	ip := net.ParseIP(host)

	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf(
			"target must be a loopback IP address",
		)
	}

	return nil
}

const (
	ModeLegacy = "legacy"
	ModeMux    = "mux"
)

// EffectiveMode preserves compatibility with existing configurations.
func (c *Config) EffectiveMode() string {
	if c == nil || c.Mode == "" {
		return ModeLegacy
	}
	return c.Mode
}

func (c *Config) Validate() error {
	if c == nil {
		return fmt.Errorf("configuration required")
	}

	if c.Transport != "tcp-tls" {
		return fmt.Errorf("unsupported transport")
	}

	switch c.EffectiveMode() {
	case ModeLegacy:
	case ModeMux:
		for _, mapping := range c.Mappings {
			if mapping.Protocol != "tcp" {
				return fmt.Errorf("MUX mode supports TCP mappings only")
			}
		}
	default:
		return fmt.Errorf("unsupported runtime mode")
	}

	for _, path := range []string{
		c.TLS.CAFile,
		c.TLS.CertFile,
		c.TLS.KeyFile,
	} {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("TLS file path required")
		}
	}

	nodes := make(map[string]bool)
	fingerprints := make(map[string]bool)
	listeners := make(map[string]bool)
	names := make(map[string]bool)

	switch c.Role {
	case "server":
		_, port, err := address(c.Listen, true)

		if err != nil {
			return fmt.Errorf("invalid server listen: %w", err)
		}

		listeners[fmt.Sprintf("tcp:%d", port)] = true

		if c.Remote != "" || c.NodeID != "" ||
			c.TLS.ServerName != "" ||
			c.TLS.ServerFingerprint != "" {
			return fmt.Errorf("unexpected client settings")
		}

		if len(c.Nodes) < 1 || len(c.Nodes) > MaxNodes {
			return fmt.Errorf("invalid node count")
		}

		for _, node := range c.Nodes {
			if !validID.MatchString(node.ID) {
				return fmt.Errorf("invalid node ID")
			}

			if nodes[node.ID] {
				return fmt.Errorf("duplicate node ID")
			}

			if !fingerprintValid(node.Fingerprint) {
				return fmt.Errorf("invalid node fingerprint")
			}

			fp := strings.ToLower(node.Fingerprint)

			if fingerprints[fp] {
				return fmt.Errorf("duplicate node fingerprint")
			}

			fingerprints[fp] = true
			nodes[node.ID] = true
		}

	case "client":
		if _, _, err := address(c.Remote, false); err != nil {
			return fmt.Errorf("invalid remote: %w", err)
		}

		if c.Listen != "" || len(c.Nodes) != 0 {
			return fmt.Errorf("unexpected server settings")
		}

		if !validID.MatchString(c.NodeID) {
			return fmt.Errorf("invalid client node ID")
		}

		if strings.TrimSpace(c.TLS.ServerName) == "" ||
			!fingerprintValid(c.TLS.ServerFingerprint) {
			return fmt.Errorf("server identity required")
		}

		nodes[c.NodeID] = true

	default:
		return fmt.Errorf("invalid role")
	}

	if len(c.Mappings) < 1 ||
		len(c.Mappings) > MaxMappings {
		return fmt.Errorf("invalid mapping count")
	}

	for _, m := range c.Mappings {
		if !validID.MatchString(m.Name) || names[m.Name] {
			return fmt.Errorf("invalid or duplicate mapping name")
		}

		names[m.Name] = true

		if !nodes[m.NodeID] {
			return fmt.Errorf("unknown mapping node")
		}

		if m.Protocol != "tcp" && m.Protocol != "udp" {
			return fmt.Errorf("invalid mapping protocol")
		}

		if err := validateTarget(m.Target); err != nil {
			return fmt.Errorf("mapping %s: %w", m.Name, err)
		}

		if c.Role == "server" {
			_, port, err := address(m.Listen, true)

			if err != nil {
				return err
			}

			key := fmt.Sprintf("%s:%d", m.Protocol, port)

			if listeners[key] {
				return fmt.Errorf("listener port conflict")
			}

			listeners[key] = true

		} else if m.Listen != "" {
			return fmt.Errorf("client cannot define public listener")
		}
	}

	return nil
}
