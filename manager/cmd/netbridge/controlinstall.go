package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

func rc364ControlPort(tunnel int, ports []int) (int, error) {
	if tunnel < 1024 || tunnel >= 65535 {
		return 0, fmt.Errorf("invalid tunnel port for control")
	}

	port := tunnel + 1

	for _, existing := range ports {
		if existing == port {
			return 0, fmt.Errorf(
				"port %d is reserved for live control", port,
			)
		}
	}

	return port, nil
}

var rc364InstallControl = func(
	request nativeInstallRequest,
	ip string,
	tunnel int,
	ports []int,
	peerPin string,
) error {
	return fmt.Errorf("live control installation requires Linux")
}

func rc364ExtractPeerPin(data []byte) (string, error) {
	var doc any

	if err := json.Unmarshal(data, &doc); err != nil {
		return "", err
	}

	pins := []string{}

	var walk func(any)
	walk = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			for key, child := range node {
				normalized := strings.NewReplacer(
					"_", "", "-", "",
				).Replace(strings.ToLower(key))

				if normalized == "fingerprint" ||
					normalized == "serverfingerprint" {

					if text, ok := child.(string); ok {
						decoded, err := hex.DecodeString(text)
						if err == nil && len(decoded) == 32 {
							pins = append(pins, text)
						}
					}
				} else {
					walk(child)
				}
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}

	walk(doc)

	if len(pins) != 1 {
		return "", fmt.Errorf(
			"expected one authenticated peer fingerprint",
		)
	}

	return pins[0], nil
}
