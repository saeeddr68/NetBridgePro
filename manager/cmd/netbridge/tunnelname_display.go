package main

import (
	"encoding/json"
	"io"
	"strings"
)

var installedTunnelName = func() string {
	return ""
}

var installedTunnelRole = func() string {
	return ""
}

func decodeTunnelName(data []byte) string {
	name := string(data)

	if validateTunnelName(name) != nil {
		return ""
	}

	return name
}

func decodeTunnelRole(data []byte) string {
	var config struct {
		Role string `json:"role"`
	}

	if json.Unmarshal(data, &config) != nil {
		return ""
	}

	switch config.Role {
	case "server", "client":
		return config.Role
	default:
		return ""
	}
}

func displayInstalledRole(role string) string {
	switch strings.ToLower(role) {
	case "server", "client":
		return formatTunnelRole(role, installedTunnelName())
	default:
		return role
	}
}

func showInstalledTunnelIdentity(out io.Writer) {
	role := installedTunnelRole()

	if role == "" {
		return
	}

	serverRow(out, "Tunnel role", displayInstalledRole(role))
}
