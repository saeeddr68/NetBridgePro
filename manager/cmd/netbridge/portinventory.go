package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

const managedMaxConfigSize = 1024 * 1024

type managedPortMapping struct {
	Name     string `json:"name"`
	NodeID   string `json:"node_id"`
	Protocol string `json:"protocol"`
	Listen   string `json:"listen"`
	Target   string `json:"target"`
}

type managedPortConfig struct {
	Role      string               `json:"role"`
	Mode      string               `json:"mode"`
	Transport string               `json:"transport"`
	Listen    string               `json:"listen"`
	Remote    string               `json:"remote"`
	Mappings  []managedPortMapping `json:"mappings"`
}

type managedPortRow struct {
	Name          string
	NodeID        string
	Protocol      string
	IranPort      int
	ForeignPort   int
	ListenAddress string
	TargetAddress string
}

type managedPortInventory struct {
	Role       string
	TunnelPort int
	Rows       []managedPortRow
}

func managedEndpointPort(address string) (int, error) {
	_, value, err := net.SplitHostPort(address)

	if err != nil {
		return 0, fmt.Errorf("invalid endpoint: %w", err)
	}

	if value == "" {
		return 0, fmt.Errorf("missing port")
	}

	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("invalid port")
		}
	}

	port, err := strconv.Atoi(value)

	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("port outside valid range")
	}

	return port, nil
}

func parseManagedPorts(
	data []byte,
) (managedPortInventory, error) {
	var result managedPortInventory

	if len(data) == 0 ||
		len(data) > managedMaxConfigSize {
		return result, fmt.Errorf("invalid config size")
	}

	var config managedPortConfig

	decoder := json.NewDecoder(bytes.NewReader(data))

	if err := decoder.Decode(&config); err != nil {
		return result, err
	}

	var trailing any

	if err := decoder.Decode(&trailing); err != io.EOF {
		return result, fmt.Errorf("unexpected trailing data")
	}

	if config.Mode != "mux" ||
		config.Transport != "tcp-tls" {
		return result, fmt.Errorf(
			"unsupported tunnel configuration",
		)
	}

	switch config.Role {
	case "server":
		result.Role = "Server"

		port, err := managedEndpointPort(config.Listen)

		if err != nil {
			return result, err
		}

		result.TunnelPort = port

	case "client":
		result.Role = "Client"

		port, err := managedEndpointPort(config.Remote)

		if err != nil {
			return result, err
		}

		result.TunnelPort = port

	default:
		return result, fmt.Errorf("unsupported role")
	}

	if len(config.Mappings) == 0 ||
		len(config.Mappings) > 256 {
		return result, fmt.Errorf("invalid mapping count")
	}

	names := make(map[string]bool)
	ports := make(map[int]bool)

	if config.Role == "server" {
		ports[result.TunnelPort] = true
	}

	for _, mapping := range config.Mappings {
		if strings.TrimSpace(mapping.Name) == "" ||
			strings.TrimSpace(mapping.NodeID) == "" {
			return result, fmt.Errorf("invalid mapping identity")
		}

		if names[mapping.Name] {
			return result, fmt.Errorf("duplicate mapping name")
		}

		names[mapping.Name] = true

		if mapping.Protocol != "tcp" {
			return result, fmt.Errorf("unsupported protocol")
		}

		host, _, err := net.SplitHostPort(mapping.Target)

		if err != nil {
			return result, err
		}

		ip := net.ParseIP(host)

		if ip == nil || !ip.IsLoopback() {
			return result, fmt.Errorf(
				"target must use a loopback IP",
			)
		}

		target, err := managedEndpointPort(mapping.Target)

		if err != nil {
			return result, err
		}

		row := managedPortRow{
			Name:          mapping.Name,
			NodeID:        mapping.NodeID,
			Protocol:      "TCP",
			ForeignPort:   target,
			ListenAddress: mapping.Listen,
			TargetAddress: mapping.Target,
		}

		if config.Role == "server" {
			port, err := managedEndpointPort(mapping.Listen)

			if err != nil {
				return result, err
			}

			if ports[port] {
				return result, fmt.Errorf(
					"duplicate or reserved listening port",
				)
			}

			ports[port] = true
			row.IranPort = port
		} else if mapping.Listen != "" {
			return result, fmt.Errorf(
				"unexpected foreign listening address",
			)
		}

		result.Rows = append(result.Rows, row)
	}

	return result, nil
}

func printManagedPorts(out io.Writer, inventory managedPortInventory) {
	uiHeading(out, "TUNNEL PORTS")
	serverRow(out, "Tunnel role", displayInstalledRole(inventory.Role))
	serverRow(out, "Tunnel port", strconv.Itoa(inventory.TunnelPort))
	serverRow(out, "Mappings", strconv.Itoa(len(inventory.Rows)))
	for i, row := range inventory.Rows {
		uiRule(out)
		fmt.Fprintf(out, "MAPPING %02d - %q\n", i+1, row.Name)
		iran := "Unknown (remote configuration)"
		if row.IranPort > 0 {
			iran = strconv.Itoa(row.IranPort)
		}
		serverRow(out, "Server public", iran)
		serverRow(out, "Client target", strconv.Itoa(row.ForeignPort))
		serverRow(out, "Protocol", row.Protocol)
	}
	uiRule(out)
	fmt.Fprintln(out, "Configured ports only.")
	fmt.Fprintln(out, "Live connectivity: not verified.")
}
