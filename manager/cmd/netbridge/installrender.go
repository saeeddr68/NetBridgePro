package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

func renderNativeConfig(
	data []byte,
	role string,
	layout nativeInstallLayout,
) ([]byte, error) {
	config, err := prepareNativeConfig(data, role)

	if err != nil {
		return nil, err
	}

	defer clear(config)

	var fields map[string]json.RawMessage

	if err := json.Unmarshal(config, &fields); err != nil {
		return nil, err
	}

	var tls map[string]json.RawMessage

	if err := json.Unmarshal(fields["tls"], &tls); err != nil {
		return nil, err
	}

	if tls == nil {
		return nil, fmt.Errorf("TLS configuration missing")
	}

	paths := map[string]string{
		"ca_file":   "ca.crt",
		"cert_file": "node.crt",
		"key_file":  "node.key",
	}

	for key, name := range paths {
		value, err := json.Marshal(
			filepath.Join(layout.ConfigDir, name),
		)

		if err != nil {
			return nil, err
		}

		tls[key] = value
	}

	fields["tls"], err = json.Marshal(tls)

	if err != nil {
		return nil, err
	}

	return json.MarshalIndent(fields, "", "  ")
}

func safeNativeUnitPath(path string) bool {
	if !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return false
	}

	for _, c := range path {
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case strings.ContainsRune("/._-:\\", c):
		default:
			return false
		}
	}

	return true
}

func renderNativeUnit(
	role string,
	layout nativeInstallLayout,
) ([]byte, error) {
	if !safeNativeUnitPath(layout.CorePath) ||
		!safeNativeUnitPath(layout.ConfigDir) {
		return nil, fmt.Errorf("unsafe systemd path")
	}

	unit, err := nativeUnit(role)

	if err != nil {
		return nil, err
	}

	replacer := strings.NewReplacer(
		nativeCorePath,
		filepath.ToSlash(layout.CorePath),
		nativeConfigDir,
		filepath.ToSlash(layout.ConfigDir),
	)

	text := replacer.Replace(string(unit))
	if layout.ConfigDir == nativeConfigDir && layout.CorePath == nativeCorePath {
		text = strings.Replace(text, "[Service]\n", "[Service]\nLogNamespace=netbridge\nLogRateLimitIntervalSec=30s\nLogRateLimitBurst=500\n", 1)
	}
	return []byte(text), nil
}
