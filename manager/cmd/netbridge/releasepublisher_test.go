package main

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
)

func TestPublisherSignedReleaseExport(t *testing.T) {
	if os.Getenv("NETBRIDGE_PUBLISH_RELEASE") != "YES" {
		t.Skip("explicit publisher execution required")
	}

	input := os.Getenv("NETBRIDGE_RELEASE_INPUT")
	output := os.Getenv("NETBRIDGE_RELEASE_OUTPUT")
	keyPath := os.Getenv("NETBRIDGE_PUBLISHER_KEY")

	for _, path := range []string{
		input, output, keyPath,
	} {
		if !filepath.IsAbs(path) ||
			filepath.Clean(path) != path {
			t.Fatal("invalid publisher path")
		}
	}

	info, err := os.Lstat(keyPath)

	if err != nil {
		t.Fatal("publisher key unavailable")
	}

	if !info.Mode().IsRegular() ||
		info.Size() != ed25519.PrivateKeySize {
		t.Fatal("invalid publisher key file")
	}

	raw, err := os.ReadFile(keyPath)

	if err != nil {
		t.Fatal("publisher key read failed")
	}

	defer clear(raw)

	if len(raw) != ed25519.PrivateKeySize {
		t.Fatal("invalid publisher key length")
	}

	private := ed25519.NewKeyFromSeed(
		raw[:ed25519.SeedSize],
	)

	defer clear(private)

	if !bytes.Equal(raw, private) {
		t.Fatal("invalid publisher key")
	}

	trusted, err := trustedPublisherKey()

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(
		private.Public().(ed25519.PublicKey),
		trusted,
	) {
		t.Fatal("publisher trust mismatch")
	}

	var inputs []releaseBuildInput

	for _, arch := range []string{"amd64", "arm64"} {
		for _, component := range []string{
			"core", "manager",
		} {
			name, err := releaseArtifactName(
				component, "linux", arch,
			)

			if err != nil {
				t.Fatal(err)
			}

			inputs = append(inputs, releaseBuildInput{
				Component:    component,
				Version:      "1.0.0",
				OS:           "linux",
				Arch:         arch,
				Path:         filepath.Join(input, name),
				Protocol:     1,
				ConfigSchema: 1,
			})
		}
	}

	result, err := buildSignedRelease(
		"v.1.0.0", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := verifyTrustedPublisherManifest(
		result.Manifest, result.Signature,
	); err != nil {
		t.Fatal(err)
	}

	if len(result.Artifacts) != 4 {
		t.Fatal("incomplete artifact inventory")
	}

	if err := exportSignedRelease(
		result, trusted, output,
	); err != nil {
		t.Fatal(err)
	}

	t.Log("Publisher trust verification: PASS")
	t.Log("Four release artifacts signed: PASS")
	t.Log("Signed release export: PASS")
}

func TestPublisherSignedReleaseVerify(t *testing.T) {
	if os.Getenv("NETBRIDGE_VERIFY_RELEASE") != "YES" {
		t.Skip("explicit release verification required")
	}

	directory := os.Getenv("NETBRIDGE_RELEASE_OUTPUT")

	trusted, err := trustedPublisherKey()

	if err != nil {
		t.Fatal(err)
	}

	manifest, err := os.ReadFile(
		filepath.Join(directory, "manifest.json"),
	)

	if err != nil {
		t.Fatal(err)
	}

	signature, err := os.ReadFile(
		filepath.Join(directory, "manifest.sig"),
	)

	if err != nil {
		t.Fatal(err)
	}

	verified, err := verifySignedReleaseManifest(
		manifest, signature, trusted,
	)

	if err != nil {
		t.Fatal(err)
	}

	if verified.Release != "v.1.0.0" ||
		len(verified.Artifacts) != 4 {
		t.Fatal("unexpected release inventory")
	}

	for _, artifact := range verified.Artifacts {
		data, err := readReleaseBuildArtifact(
			filepath.Join(directory, artifact.Filename),
		)

		if err != nil {
			t.Fatal(err)
		}

		if err := verifyReleaseArtifact(
			artifact, data,
		); err != nil {
			t.Fatal(err)
		}

		if err := validateReleaseELF(
			data, artifact.Arch,
		); err != nil {
			t.Fatal(err)
		}

		t.Logf("%s: VERIFIED", artifact.Filename)
	}

	altered := append([]byte(nil), manifest...)
	altered[0] ^= 1

	if err := verifyTrustedPublisherManifest(
		altered, signature,
	); err == nil {
		t.Fatal("tampered manifest accepted")
	}

	t.Log("Tampered manifest rejection: PASS")
	t.Log("Independent signed release verification: PASS")
}
