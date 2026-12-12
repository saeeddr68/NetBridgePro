package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func releaseVerifyFixture(
	t *testing.T,
) (signedReleaseManifest, []byte, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	data := []byte("test artifact bytes")
	digest := sha256.Sum256(data)

	artifact := signedReleaseArtifact{
		Component:    "core",
		Version:      "1.0.1",
		OS:           "linux",
		Arch:         "amd64",
		Filename:     "netbridge-core-linux-amd64",
		SHA256:       hex.EncodeToString(digest[:]),
		Size:         int64(len(data)),
		Protocol:     1,
		ConfigSchema: 1,
	}

	manifest := signedReleaseManifest{
		Schema:    1,
		Product:   "NetBridge Pro",
		Release:   "v.1.0.1",
		Artifacts: []signedReleaseArtifact{artifact},
	}

	return manifest, data, public, private
}

func releaseVerifyEncode(
	t *testing.T,
	manifest signedReleaseManifest,
) []byte {
	t.Helper()

	data, err := json.Marshal(manifest)

	if err != nil {
		t.Fatal(err)
	}

	return data
}

func TestReleaseVerifyValid(t *testing.T) {
	manifest, artifact, public, private :=
		releaseVerifyFixture(t)

	data := releaseVerifyEncode(t, manifest)
	signature := ed25519.Sign(private, data)

	verified, err := verifySignedReleaseManifest(
		data, signature, public,
	)

	if err != nil {
		t.Fatal(err)
	}

	selected, err := selectSignedReleaseArtifact(
		verified, "core", "linux", "amd64",
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := verifyReleaseArtifact(
		selected, artifact,
	); err != nil {
		t.Fatal(err)
	}

	if err := checkReleaseCompatibility(
		selected, "1.0.0", 1, 1,
	); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseVerifySignature(t *testing.T) {
	manifest, _, public, private :=
		releaseVerifyFixture(t)

	data := releaseVerifyEncode(t, manifest)
	signature := ed25519.Sign(private, data)

	tampered := bytes.Replace(
		data,
		[]byte("1.0.1"),
		[]byte("9.0.1"),
		1,
	)

	if _, err := verifySignedReleaseManifest(
		tampered, signature, public,
	); err == nil {
		t.Fatal("tampered manifest accepted")
	}

	other, _, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := verifySignedReleaseManifest(
		data, signature, other,
	); err == nil {
		t.Fatal("untrusted key accepted")
	}

	if _, err := verifySignedReleaseManifest(
		data, nil, public,
	); err == nil {
		t.Fatal("unsigned manifest accepted")
	}
}

func TestReleaseVerifyArtifactTampering(t *testing.T) {
	manifest, data, _, _ := releaseVerifyFixture(t)

	artifact := manifest.Artifacts[0]

	changed := bytes.Clone(data)
	changed[0] ^= 1

	if err := verifyReleaseArtifact(
		artifact, changed,
	); err == nil {
		t.Fatal("tampered binary accepted")
	}

	if err := verifyReleaseArtifact(
		artifact, data[:len(data)-1],
	); err == nil {
		t.Fatal("truncated binary accepted")
	}
}

func TestReleaseVerifyArchitecture(t *testing.T) {
	manifest, _, _, _ := releaseVerifyFixture(t)

	arm := manifest.Artifacts[0]
	arm.Arch = "arm64"
	arm.Filename = "netbridge-core-linux-arm64"

	manager := arm
	manager.Component = "manager"
	manager.Version = "1.0.3"
	manager.Filename = "netbridge-linux-arm64"

	manifest.Artifacts = append(
		manifest.Artifacts, arm, manager,
	)

	selected, err := selectSignedReleaseArtifact(
		manifest, "manager", "linux", "arm64",
	)

	if err != nil ||
		selected.Version != "1.0.3" {
		t.Fatal("incorrect component selection")
	}

	if _, err := selectSignedReleaseArtifact(
		manifest, "core", "linux", "386",
	); err == nil {
		t.Fatal("unsupported architecture accepted")
	}

	if _, err := selectSignedReleaseArtifact(
		manifest, "manager", "linux", "amd64",
	); err == nil {
		t.Fatal("missing artifact accepted")
	}
}

func TestReleaseVerifyInvalidManifest(t *testing.T) {
	cases := map[string]func(*signedReleaseManifest){
		"schema": func(m *signedReleaseManifest) {
			m.Schema = 2
		},
		"product": func(m *signedReleaseManifest) {
			m.Product = "Other Product"
		},
		"filename": func(m *signedReleaseManifest) {
			m.Artifacts[0].Filename = "../../core"
		},
		"version": func(m *signedReleaseManifest) {
			m.Artifacts[0].Version = "latest"
		},
		"size": func(m *signedReleaseManifest) {
			m.Artifacts[0].Size = releaseArtifactLimit + 1
		},
		"digest": func(m *signedReleaseManifest) {
			m.Artifacts[0].SHA256 = "bad"
		},
		"duplicate": func(m *signedReleaseManifest) {
			m.Artifacts = append(
				m.Artifacts, m.Artifacts[0],
			)
		},
		"protocol": func(m *signedReleaseManifest) {
			m.Artifacts[0].Protocol = 0
		},
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			manifest, _, public, private :=
				releaseVerifyFixture(t)

			mutate(&manifest)

			data := releaseVerifyEncode(t, manifest)

			if _, err := verifySignedReleaseManifest(
				data,
				ed25519.Sign(private, data),
				public,
			); err == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
}

func TestReleaseVerifyStrictJSON(t *testing.T) {
	manifest, _, public, private :=
		releaseVerifyFixture(t)

	valid := string(releaseVerifyEncode(t, manifest))

	cases := []string{
		strings.Replace(
			valid, `"schema":1`,
			`"schema":1,"schema":1`, 1,
		),
		strings.Replace(
			valid, `"schema":1`,
			`"schema":1,"Schema":1`, 1,
		),
		strings.Replace(
			valid, `"component":"core"`,
			`"component":"core","component":"core"`, 1,
		),
		strings.Replace(
			valid, `"schema":1`,
			`"schema":1,"unexpected":true`, 1,
		),
		valid + "{}",
	}

	for _, value := range cases {
		data := []byte(value)

		if _, err := verifySignedReleaseManifest(
			data,
			ed25519.Sign(private, data),
			public,
		); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
}

func TestReleaseVerifyCompatibility(t *testing.T) {
	manifest, _, _, _ := releaseVerifyFixture(t)

	artifact := manifest.Artifacts[0]

	for _, version := range []string{
		"1.0.1", "1.0.2", "2.0.0", "invalid",
	} {
		if err := checkReleaseCompatibility(
			artifact, version, 1, 1,
		); err == nil {
			t.Fatal("invalid update version accepted")
		}
	}

	if err := checkReleaseCompatibility(
		artifact, "1.0.0", 2, 1,
	); err == nil {
		t.Fatal("protocol mismatch accepted")
	}

	if err := checkReleaseCompatibility(
		artifact, "1.0.0", 1, 2,
	); err == nil {
		t.Fatal("schema mismatch accepted")
	}
}

func TestReleaseVerifyVersions(t *testing.T) {
	cases := []struct {
		left     string
		right    string
		expected int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.10", "1.0.9", 1},
		{"1.9.9", "2.0.0", -1},
		{"1.1.0", "1.0.99", 1},
	}

	for _, c := range cases {
		actual, err := compareReleaseVersions(
			c.left, c.right,
		)

		if err != nil || actual != c.expected {
			t.Fatal("incorrect version comparison")
		}
	}

	for _, invalid := range []string{
		"01.0.0",
		"v.1.0.0",
		"1.0",
		"1.0.0-beta",
		"1.0.-1",
		"999999999999.0.0",
	} {
		if _, err := releaseVersionParts(
			invalid,
		); err == nil {
			t.Fatal("invalid version accepted")
		}
	}
}
