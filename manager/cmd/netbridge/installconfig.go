package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
)

const nativeConfigDir = "/etc/netbridge"
const nativeCorePath = "/usr/local/bin/netbridge-core"
const nativeServiceName = "netbridge.service"

func runtimeRole(role string) (string, error) {
	switch role {
	case "iran":
		return "server", nil
	case "foreign":
		return "client", nil
	default:
		return "", fmt.Errorf("invalid installation role")
	}
}

func prepareNativeConfig(
	data []byte,
	role string,
) ([]byte, error) {
	expected, err := runtimeRole(role)
	if err != nil {
		return nil, err
	}

	if len(data) == 0 ||
		len(data) > maxPackageFileSize {
		return nil, fmt.Errorf("invalid configuration size")
	}

	var config map[string]json.RawMessage

	decoder := json.NewDecoder(bytes.NewReader(data))

	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("invalid configuration JSON")
	}

	if config == nil {
		return nil, fmt.Errorf("configuration required")
	}

	var extra any

	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("trailing configuration data")
	}

	for name, want := range map[string]string{
		"role":      expected,
		"mode":      "mux",
		"transport": "tcp-tls",
	} {
		var value string

		if err := json.Unmarshal(
			config[name], &value,
		); err != nil || value != want {
			return nil, fmt.Errorf(
				"invalid configuration field: %s", name,
			)
		}
	}

	var tls map[string]json.RawMessage

	if err := json.Unmarshal(
		config["tls"], &tls,
	); err != nil || tls == nil {
		return nil, fmt.Errorf("TLS configuration required")
	}

	for field, filename := range map[string]string{
		"ca_file":   "ca.crt",
		"cert_file": "node.crt",
		"key_file":  "node.key",
	} {
		value, err := json.Marshal(
			path.Join(nativeConfigDir, filename),
		)
		if err != nil {
			return nil, err
		}

		tls[field] = value
	}

	tlsData, err := json.Marshal(tls)
	if err != nil {
		return nil, err
	}

	config["tls"] = tlsData

	return json.MarshalIndent(config, "", "  ")
}

func nativeUnit(role string) ([]byte, error) {
	command, err := runtimeRole(role)
	if err != nil {
		return nil, err
	}

	unit := fmt.Sprintf(`[Unit]
Description=NetBridge Pro Native Tunnel
Wants=network-online.target
After=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=10

[Service]
Type=simple
ExecStartPre=%s validate-mvp --config %s/config.json
ExecStart=%s %s --config %s/config.json
WorkingDirectory=%s
Restart=on-failure
RestartSec=3
TimeoutStopSec=15
LimitNOFILE=65536
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=full

[Install]
WantedBy=multi-user.target
`,
		nativeCorePath,
		nativeConfigDir,
		nativeCorePath,
		command,
		nativeConfigDir,
		nativeConfigDir,
	)

	return []byte(unit), nil
}
