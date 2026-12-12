package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// Synthetic ELF fixture for structural validation.
// It is not a runnable production binary.
func releaseBuilderELF(machine uint16) []byte {
	data := make([]byte, 128)

	copy(data[:4], []byte{0x7f, 'E', 'L', 'F'})

	data[4] = 2
	data[5] = 1
	data[6] = 1

	order := binary.LittleEndian

	order.PutUint16(data[16:18], 2)
	order.PutUint16(data[18:20], machine)
	order.PutUint32(data[20:24], 1)
	order.PutUint64(data[24:32], 0x400078)
	order.PutUint64(data[32:40], 64)
	order.PutUint16(data[52:54], 64)
	order.PutUint16(data[54:56], 56)
	order.PutUint16(data[56:58], 1)

	order.PutUint32(data[64:68], 1)
	order.PutUint32(data[68:72], 5)
	order.PutUint64(data[72:80], 0)
	order.PutUint64(data[80:88], 0x400000)
	order.PutUint64(data[88:96], 0x400000)
	order.PutUint64(data[96:104], 128)
	order.PutUint64(data[104:112], 128)
	order.PutUint64(data[112:120], 4096)

	return data
}

func releaseBuilderFixture(
	t *testing.T,
) ([]releaseBuildInput, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	inputs := []releaseBuildInput{
		{
			Component:    "core",
			Version:      "1.0.1",
			OS:           "linux",
			Arch:         "amd64",
			Protocol:     1,
			ConfigSchema: 1,
		},
		{
			Component:    "manager",
			Version:      "1.0.2",
			OS:           "linux",
			Arch:         "arm64",
			Protocol:     1,
			ConfigSchema: 1,
		},
	}

	for i := range inputs {
		input := &inputs[i]

		filename, err := releaseArtifactName(
			input.Component, input.OS, input.Arch,
		)

		if err != nil {
			t.Fatal(err)
		}

		input.Path = filepath.Join(dir, filename)

		machine := uint16(62)

		if input.Arch == "arm64" {
			machine = 183
		}

		if err := os.WriteFile(
			input.Path,
			releaseBuilderELF(machine),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	return inputs, public, private
}

func TestReleaseBuilderSigned(t *testing.T) {
	inputs, public, private := releaseBuilderFixture(t)

	result, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	manifest, err := verifySignedReleaseManifest(
		result.Manifest,
		result.Signature,
		public,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(manifest.Artifacts) != 2 ||
		len(result.Artifacts) != 2 {
		t.Fatal("incorrect release inventory")
	}

	for _, artifact := range manifest.Artifacts {
		if err := verifyReleaseArtifact(
			artifact,
			result.Artifacts[artifact.Filename],
		); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReleaseBuilderDeterministic(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	a, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	inputs[0], inputs[1] = inputs[1], inputs[0]

	b, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(a.Manifest, b.Manifest) ||
		!bytes.Equal(a.Signature, b.Signature) {
		t.Fatal("release output is not deterministic")
	}
}

func TestReleaseBuilderWrongArchitecture(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	if err := os.WriteFile(
		inputs[0].Path,
		releaseBuilderELF(183),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	); err == nil {
		t.Fatal("wrong architecture accepted")
	}
}

func TestReleaseBuilderInvalidBinary(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	if err := os.WriteFile(
		inputs[0].Path,
		[]byte("not an ELF executable"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	); err == nil {
		t.Fatal("invalid binary accepted")
	}
}

func TestReleaseBuilderDuplicate(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	inputs = append(inputs, inputs[0])

	if _, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	); err == nil {
		t.Fatal("duplicate artifact accepted")
	}
}

func TestReleaseBuilderInvalidKey(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	private[63] ^= 1

	if _, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	); err == nil {
		t.Fatal("inconsistent signing key accepted")
	}

	if _, err := buildSignedRelease(
		"v.1.0.2", inputs, nil,
	); err == nil {
		t.Fatal("missing signing key accepted")
	}
}

func TestReleaseBuilderInvalidMetadata(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	if _, err := buildSignedRelease(
		"latest", inputs, private,
	); err == nil {
		t.Fatal("invalid release tag accepted")
	}

	inputs[0].Protocol = 0

	if _, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	); err == nil {
		t.Fatal("invalid protocol accepted")
	}
}

func TestReleaseBuilderExport(t *testing.T) {
	inputs, public, private := releaseBuilderFixture(t)

	result, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(
		t.TempDir(), "release",
	)

	if err := exportSignedRelease(
		result, public, destination,
	); err != nil {
		t.Fatal(err)
	}

	files, err := os.ReadDir(destination)

	if err != nil {
		t.Fatal(err)
	}

	if len(files) != 4 {
		t.Fatal("unexpected exported files")
	}

	for _, name := range []string{
		"manifest.json",
		"manifest.sig",
		"netbridge-core-linux-amd64",
		"netbridge-linux-arm64",
	} {
		if _, err := os.Stat(
			filepath.Join(destination, name),
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := exportSignedRelease(
		result, public, destination,
	); err == nil {
		t.Fatal("existing release overwritten")
	}
}

func TestReleaseBuilderExportTampering(t *testing.T) {
	inputs, public, private := releaseBuilderFixture(t)

	result, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	result.Artifacts["netbridge-core-linux-amd64"][0] ^= 1

	destination := filepath.Join(
		t.TempDir(), "release",
	)

	if err := exportSignedRelease(
		result, public, destination,
	); err == nil {
		t.Fatal("tampered artifact exported")
	}

	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("failed export created destination")
	}
}

func TestReleaseBuilderExportWrongKey(t *testing.T) {
	inputs, _, private := releaseBuilderFixture(t)

	result, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	other, _, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(
		t.TempDir(), "release",
	)

	if err := exportSignedRelease(
		result, other, destination,
	); err == nil {
		t.Fatal("untrusted release exported")
	}
}

func TestReleaseBuilderInvalidEntry(t *testing.T) {
	data := releaseBuilderELF(62)

	binary.LittleEndian.PutUint64(
		data[24:32], 0,
	)

	if err := validateReleaseELF(
		data, "amd64",
	); err == nil {
		t.Fatal("invalid entry point accepted")
	}
}
