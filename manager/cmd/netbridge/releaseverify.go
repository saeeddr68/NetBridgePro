package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const releaseManifestLimit = 64 * 1024
const releaseArtifactLimit = 64 * 1024 * 1024

type signedReleaseArtifact struct {
	Component    string `json:"component"`
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	Filename     string `json:"filename"`
	SHA256       string `json:"sha256"`
	Size         int64  `json:"size"`
	Protocol     int    `json:"protocol"`
	ConfigSchema int    `json:"config_schema"`
}

type signedReleaseManifest struct {
	Schema    int                     `json:"schema"`
	Product   string                  `json:"product"`
	Release   string                  `json:"release"`
	Artifacts []signedReleaseArtifact `json:"artifacts"`
}

var releaseVersionPattern = regexp.MustCompile(
	`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`,
)

func releaseVersionParts(
	value string,
) ([3]int, error) {
	var result [3]int

	if !releaseVersionPattern.MatchString(value) {
		return result, fmt.Errorf("invalid release version")
	}

	for i, part := range strings.Split(value, ".") {
		n, err := strconv.Atoi(part)

		if err != nil {
			return result, err
		}

		result[i] = n
	}

	return result, nil
}

func compareReleaseVersions(
	left, right string,
) (int, error) {
	a, err := releaseVersionParts(left)

	if err != nil {
		return 0, err
	}

	b, err := releaseVersionParts(right)

	if err != nil {
		return 0, err
	}

	for i := range a {
		if a[i] < b[i] {
			return -1, nil
		}

		if a[i] > b[i] {
			return 1, nil
		}
	}

	return 0, nil
}

func releaseArtifactName(
	component, osName, arch string,
) (string, error) {
	if component != "core" &&
		component != "manager" {
		return "", fmt.Errorf("unsupported component")
	}

	if osName != "linux" {
		return "", fmt.Errorf("unsupported operating system")
	}

	if arch != "amd64" && arch != "arm64" {
		return "", fmt.Errorf("unsupported architecture")
	}

	name := "netbridge"

	if component == "core" {
		name = "netbridge-core"
	}

	return name + "-" + osName + "-" + arch, nil
}

func validateSignedReleaseArtifact(
	a signedReleaseArtifact,
) error {
	if _, err := releaseVersionParts(a.Version); err != nil {
		return err
	}

	expected, err := releaseArtifactName(
		a.Component, a.OS, a.Arch,
	)

	if err != nil {
		return err
	}

	if a.Filename != expected {
		return fmt.Errorf("unexpected artifact filename")
	}

	digest, err := hex.DecodeString(a.SHA256)

	if err != nil ||
		len(digest) != sha256.Size ||
		a.SHA256 != strings.ToLower(a.SHA256) {
		return fmt.Errorf("invalid artifact SHA256")
	}

	if a.Size < 1 || a.Size > releaseArtifactLimit {
		return fmt.Errorf("invalid artifact size")
	}

	if a.Protocol < 1 || a.ConfigSchema < 1 {
		return fmt.Errorf("invalid compatibility metadata")
	}

	return nil
}

// Reject duplicate JSON keys at every nesting level.
func rejectReleaseDuplicateKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))

	var walk func(int) error

	walk = func(depth int) error {
		if depth > 16 {
			return fmt.Errorf("manifest nesting limit exceeded")
		}

		token, err := decoder.Token()

		if err != nil {
			return err
		}

		delimiter, ok := token.(json.Delim)

		if !ok {
			return nil
		}

		switch delimiter {
		case '{':
			keys := make(map[string]bool)

			for decoder.More() {
				keyToken, err := decoder.Token()

				if err != nil {
					return err
				}

				key, ok := keyToken.(string)

				if !ok {
					return fmt.Errorf("invalid JSON key")
				}

				normalized := strings.ToLower(key)

				if keys[normalized] {
					return fmt.Errorf("duplicate JSON key")
				}

				keys[normalized] = true

				if err := walk(depth + 1); err != nil {
					return err
				}
			}

		case '[':
			for decoder.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}

		default:
			return fmt.Errorf("unexpected JSON delimiter")
		}

		_, err = decoder.Token()
		return err
	}

	if err := walk(0); err != nil {
		return err
	}

	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON")
	}

	return nil
}

func verifySignedReleaseManifest(
	data, signature []byte,
	trustedKey ed25519.PublicKey,
) (signedReleaseManifest, error) {
	var result signedReleaseManifest

	if len(data) == 0 ||
		len(data) > releaseManifestLimit {
		return result, fmt.Errorf("invalid manifest size")
	}

	if len(trustedKey) != ed25519.PublicKeySize ||
		len(signature) != ed25519.SignatureSize {
		return result, fmt.Errorf("invalid signature or key size")
	}

	if !ed25519.Verify(trustedKey, data, signature) {
		return result, fmt.Errorf("release signature rejected")
	}

	if err := rejectReleaseDuplicateKeys(data); err != nil {
		return result, err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&result); err != nil {
		return result, err
	}

	var trailing any

	if err := decoder.Decode(&trailing); err != io.EOF {
		return result, fmt.Errorf("unexpected manifest data")
	}

	if result.Schema != 1 ||
		result.Product != "NetBridge Pro" {
		return result, fmt.Errorf("unsupported release manifest")
	}

	if !strings.HasPrefix(result.Release, "v.") {
		return result, fmt.Errorf("invalid release tag")
	}

	if _, err := releaseVersionParts(
		strings.TrimPrefix(result.Release, "v."),
	); err != nil {
		return result, err
	}

	if len(result.Artifacts) < 1 ||
		len(result.Artifacts) > 4 {
		return result, fmt.Errorf("invalid artifact count")
	}

	seen := make(map[string]bool)

	for _, artifact := range result.Artifacts {
		if err := validateSignedReleaseArtifact(
			artifact,
		); err != nil {
			return result, err
		}

		if seen[artifact.Filename] {
			return result, fmt.Errorf("duplicate artifact")
		}

		seen[artifact.Filename] = true
	}

	return result, nil
}

func selectSignedReleaseArtifact(
	manifest signedReleaseManifest,
	component, osName, arch string,
) (signedReleaseArtifact, error) {
	var result signedReleaseArtifact

	expected, err := releaseArtifactName(
		component, osName, arch,
	)

	if err != nil {
		return result, err
	}

	for _, artifact := range manifest.Artifacts {
		if artifact.Filename == expected &&
			artifact.Component == component &&
			artifact.OS == osName &&
			artifact.Arch == arch {
			return artifact, nil
		}
	}

	return result, fmt.Errorf("compatible artifact not found")
}

func verifyReleaseArtifact(
	artifact signedReleaseArtifact,
	data []byte,
) error {
	if err := validateSignedReleaseArtifact(
		artifact,
	); err != nil {
		return err
	}

	if int64(len(data)) != artifact.Size {
		return fmt.Errorf("artifact size mismatch")
	}

	digest := sha256.Sum256(data)

	if hex.EncodeToString(digest[:]) != artifact.SHA256 {
		return fmt.Errorf("artifact SHA256 mismatch")
	}

	return nil
}

func checkReleaseCompatibility(
	artifact signedReleaseArtifact,
	currentVersion string,
	protocol, configSchema int,
) error {
	if err := validateSignedReleaseArtifact(
		artifact,
	); err != nil {
		return err
	}

	order, err := compareReleaseVersions(
		artifact.Version, currentVersion,
	)

	if err != nil {
		return err
	}

	if order <= 0 {
		return fmt.Errorf("update must be newer than installed version")
	}

	if artifact.Protocol != protocol {
		return fmt.Errorf("protocol compatibility mismatch")
	}

	if artifact.ConfigSchema != configSchema {
		return fmt.Errorf("configuration schema mismatch")
	}

	return nil
}
