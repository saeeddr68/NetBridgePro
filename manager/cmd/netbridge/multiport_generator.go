package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
)

type multiPortMapping struct {
	Name     string `json:"name"`
	NodeID   string `json:"node_id"`
	Protocol string `json:"protocol"`
	Listen   string `json:"listen"`
	Target   string `json:"target"`
}

// expandMultiPortConfig transforms a fresh single-port
// MUX template without changing its identity or TLS fields.
func expandMultiPortConfig(
	data []byte,
	role string,
	tunnel int,
	ports []int,
) ([]byte, error) {
	if err := validateMultiPorts(ports, tunnel); err != nil {
		return nil, err
	}

	if role != "server" && role != "client" {
		return nil, fmt.Errorf("invalid role")
	}

	if len(data) == 0 || len(data) > 1024*1024 {
		return nil, fmt.Errorf("invalid template size")
	}

	var config map[string]json.RawMessage

	decoder := json.NewDecoder(bytes.NewReader(data))

	if err := decoder.Decode(&config); err != nil || config == nil {
		return nil, fmt.Errorf("invalid template JSON")
	}

	var extra any

	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing data")
	}

	for field, expected := range map[string]string{
		"role":      role,
		"mode":      "mux",
		"transport": "tcp-tls",
	} {
		var actual string

		if err := json.Unmarshal(config[field], &actual); err != nil ||
			actual != expected {
			return nil, fmt.Errorf("invalid template field: %s", field)
		}
	}

	endpointField := "listen"
	if role == "client" {
		endpointField = "remote"
	}

	var endpoint string

	if err := json.Unmarshal(config[endpointField], &endpoint); err != nil {
		return nil, fmt.Errorf("invalid tunnel endpoint")
	}

	_, portText, err := net.SplitHostPort(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid tunnel endpoint")
	}

	actualPort, err := strconv.Atoi(portText)
	if err != nil || actualPort != tunnel {
		return nil, fmt.Errorf("tunnel port mismatch")
	}

	var template []multiPortMapping

	if err := json.Unmarshal(config["mappings"], &template); err != nil ||
		len(template) != 1 {
		return nil, fmt.Errorf("single mapping template required")
	}

	base := template[0]

	if base.Name != "tcp-main" ||
		base.Protocol != "tcp" ||
		base.NodeID == "" {
		return nil, fmt.Errorf("invalid mapping template")
	}

	if role == "client" {
		var node string

		if err := json.Unmarshal(config["node_id"], &node); err != nil ||
			node != base.NodeID || base.Listen != "" {
			return nil, fmt.Errorf("invalid client mapping identity")
		}
	} else {
		var nodes []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}

		if err := json.Unmarshal(config["nodes"], &nodes); err != nil ||
			len(nodes) != 1 ||
			nodes[0].ID != base.NodeID ||
			!nodes[0].Enabled {
			return nil, fmt.Errorf("invalid server mapping identity")
		}
	}

	host, _, err := net.SplitHostPort(base.Target)
	if err != nil || host != "127.0.0.1" {
		return nil, fmt.Errorf("invalid template target")
	}

	mappings := make([]multiPortMapping, 0, len(ports))

	for _, port := range ports {
		mapping := multiPortMapping{
			Name:     fmt.Sprintf("tcp-%d", port),
			NodeID:   base.NodeID,
			Protocol: "tcp",
			Target: net.JoinHostPort(
				"127.0.0.1", strconv.Itoa(port),
			),
		}

		if role == "server" {
			mapping.Listen = net.JoinHostPort(
				"", strconv.Itoa(port),
			)
		}

		mappings = append(mappings, mapping)
	}

	encoded, err := json.Marshal(mappings)
	if err != nil {
		return nil, err
	}

	config["mappings"] = encoded

	return json.MarshalIndent(config, "", "  ")
}
