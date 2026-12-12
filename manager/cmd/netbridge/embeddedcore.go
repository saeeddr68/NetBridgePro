package main

import (
	"embed"
	"fmt"
	"runtime"
	"strings"
)

//go:embed embeddedcore/*
var embeddedCoreFS embed.FS

func readEmbeddedCore(arch string) ([]byte, string, error) {
	switch arch {
	case "amd64", "arm64":
	default:
		return nil, "", fmt.Errorf("unsupported architecture: %s", arch)
	}

	name := "embeddedcore/core-linux-" + arch

	data, err := embeddedCoreFS.ReadFile(name)
	if err != nil {
		return nil, "", err
	}

	if len(data) == 0 || len(data) > maxOfflineCoreSize {
		clear(data)
		return nil, "", fmt.Errorf("invalid embedded core size")
	}

	manifest, err := embeddedCoreFS.ReadFile(name + ".sha256")
	if err != nil {
		clear(data)
		return nil, "", err
	}

	digest := strings.TrimSpace(string(manifest))

	if !validOfflineDigest(digest) {
		clear(data)
		return nil, "", fmt.Errorf("invalid embedded digest")
	}

	if err := validateCoreDigest(data, digest); err != nil {
		clear(data)
		return nil, "", err
	}

	return data, digest, nil
}

func currentEmbeddedCore() ([]byte, string, error) {
	return readEmbeddedCore(runtime.GOARCH)
}
