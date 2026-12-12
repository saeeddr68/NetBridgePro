package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

type releaseBuildInput struct {
	Component    string
	Version      string
	OS           string
	Arch         string
	Path         string
	Protocol     int
	ConfigSchema int
}

type releaseBuildResult struct {
	Manifest  []byte
	Signature []byte
	Artifacts map[string][]byte
}

func readReleaseBuildArtifact(
	path string,
) ([]byte, error) {
	if !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return nil, fmt.Errorf("invalid artifact path")
	}

	info, err := os.Lstat(path)

	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() < 1 ||
		info.Size() > releaseArtifactLimit {
		return nil, fmt.Errorf("invalid artifact file")
	}

	f, err := os.Open(path)

	if err != nil {
		return nil, err
	}

	defer f.Close()

	opened, err := f.Stat()

	if err != nil {
		return nil, err
	}

	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("artifact file changed")
	}

	data, err := io.ReadAll(
		io.LimitReader(f, releaseArtifactLimit+1),
	)

	if err != nil {
		return nil, err
	}

	if int64(len(data)) != info.Size() ||
		len(data) > releaseArtifactLimit {
		return nil, fmt.Errorf("artifact size changed")
	}

	return data, nil
}

func validateReleaseELF(
	data []byte,
	arch string,
) error {
	binary, err := elf.NewFile(
		bytes.NewReader(data),
	)

	if err != nil {
		return fmt.Errorf("invalid ELF artifact: %w", err)
	}

	defer binary.Close()

	if binary.Class != elf.ELFCLASS64 ||
		binary.Data != elf.ELFDATA2LSB {
		return fmt.Errorf("unsupported ELF format")
	}

	if binary.Type != elf.ET_EXEC &&
		binary.Type != elf.ET_DYN {
		return fmt.Errorf("ELF is not executable")
	}

	switch arch {
	case "amd64":
		if binary.Machine != elf.EM_X86_64 {
			return fmt.Errorf("AMD64 architecture mismatch")
		}

	case "arm64":
		if binary.Machine != elf.EM_AARCH64 {
			return fmt.Errorf("ARM64 architecture mismatch")
		}

	default:
		return fmt.Errorf("unsupported ELF architecture")
	}

	executable := false

	for _, segment := range binary.Progs {
		if segment.Type != elf.PT_LOAD ||
			segment.Flags&elf.PF_X == 0 {
			continue
		}

		if segment.Off > uint64(len(data)) ||
			segment.Filesz > uint64(len(data))-segment.Off {
			return fmt.Errorf("invalid executable segment")
		}

		if segment.Filesz == 0 ||
			segment.Filesz > segment.Memsz {
			continue
		}

		if binary.Entry >= segment.Vaddr &&
			binary.Entry-segment.Vaddr < segment.Filesz {
			executable = true
		}
	}

	if !executable {
		return fmt.Errorf("missing executable entry point")
	}

	return nil
}

func buildSignedRelease(
	release string,
	inputs []releaseBuildInput,
	private ed25519.PrivateKey,
) (releaseBuildResult, error) {
	var result releaseBuildResult

	if len(private) != ed25519.PrivateKeySize {
		return result, fmt.Errorf("invalid signing key")
	}

	canonical := ed25519.NewKeyFromSeed(
		private[:ed25519.SeedSize],
	)

	defer clear(canonical)

	if !bytes.Equal(canonical, private) {
		return result, fmt.Errorf("inconsistent signing key")
	}

	if len(inputs) < 1 || len(inputs) > 4 {
		return result, fmt.Errorf("invalid release input count")
	}

	manifest := signedReleaseManifest{
		Schema:  1,
		Product: "NetBridge Pro",
		Release: release,
	}

	artifacts := make(map[string][]byte)

	for _, input := range inputs {
		filename, err := releaseArtifactName(
			input.Component,
			input.OS,
			input.Arch,
		)

		if err != nil {
			return result, err
		}

		if _, exists := artifacts[filename]; exists {
			return result, fmt.Errorf("duplicate artifact")
		}

		if filepath.Base(input.Path) != filename {
			return result, fmt.Errorf("artifact filename mismatch")
		}

		data, err := readReleaseBuildArtifact(input.Path)

		if err != nil {
			return result, err
		}

		if err := validateReleaseELF(
			data, input.Arch,
		); err != nil {
			return result, err
		}

		digest := sha256.Sum256(data)

		artifact := signedReleaseArtifact{
			Component:    input.Component,
			Version:      input.Version,
			OS:           input.OS,
			Arch:         input.Arch,
			Filename:     filename,
			SHA256:       hex.EncodeToString(digest[:]),
			Size:         int64(len(data)),
			Protocol:     input.Protocol,
			ConfigSchema: input.ConfigSchema,
		}

		if err := validateSignedReleaseArtifact(
			artifact,
		); err != nil {
			return result, err
		}

		manifest.Artifacts = append(
			manifest.Artifacts, artifact,
		)

		artifacts[filename] = data
	}

	sort.Slice(
		manifest.Artifacts,
		func(i, j int) bool {
			return manifest.Artifacts[i].Filename <
				manifest.Artifacts[j].Filename
		},
	)

	data, err := json.MarshalIndent(
		manifest, "", "  ",
	)

	if err != nil {
		return result, err
	}

	data = append(data, '\n')

	signature := ed25519.Sign(private, data)

	public := private.Public().(ed25519.PublicKey)

	verified, err := verifySignedReleaseManifest(
		data, signature, public,
	)

	if err != nil {
		return result, err
	}

	for _, artifact := range verified.Artifacts {
		if err := verifyReleaseArtifact(
			artifact,
			artifacts[artifact.Filename],
		); err != nil {
			return result, err
		}
	}

	return releaseBuildResult{
		Manifest:  data,
		Signature: signature,
		Artifacts: artifacts,
	}, nil
}
