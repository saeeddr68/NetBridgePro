package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
)

type releaseUpdateRequest struct {
	Component      string
	OS             string
	Arch           string
	CurrentVersion string
	Protocol       int
	ConfigSchema   int
}

type releaseUpdateCandidate struct {
	Release   string
	Artifact  signedReleaseArtifact
	Manifest  []byte
	Signature []byte
	Binary    []byte
}

type releaseAssetReader func(
	context.Context, string, int64,
) ([]byte, error)

func acquireReleaseUpdate(
	ctx context.Context,
	request releaseUpdateRequest,
	trustedKey ed25519.PublicKey,
	read releaseAssetReader,
) (releaseUpdateCandidate, error) {
	var result releaseUpdateCandidate

	if read == nil {
		return result, fmt.Errorf("update source unavailable")
	}

	if len(trustedKey) != ed25519.PublicKeySize {
		return result, fmt.Errorf("trusted release key unavailable")
	}

	if _, err := releaseArtifactName(
		request.Component,
		request.OS,
		request.Arch,
	); err != nil {
		return result, err
	}

	if _, err := releaseVersionParts(
		request.CurrentVersion,
	); err != nil {
		return result, err
	}

	if request.Protocol < 1 ||
		request.ConfigSchema < 1 {
		return result, fmt.Errorf("invalid compatibility policy")
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}

	manifestData, err := read(
		ctx, "manifest.json", releaseManifestLimit,
	)

	if err != nil {
		return result, err
	}

	signature, err := read(
		ctx, "manifest.sig", ed25519.SignatureSize,
	)

	if err != nil {
		return result, err
	}

	manifest, err := verifySignedReleaseManifest(
		manifestData,
		signature,
		trustedKey,
	)

	if err != nil {
		return result, err
	}

	artifact, err := selectSignedReleaseArtifact(
		manifest,
		request.Component,
		request.OS,
		request.Arch,
	)

	if err != nil {
		return result, err
	}

	if err := checkReleaseCompatibility(
		artifact,
		request.CurrentVersion,
		request.Protocol,
		request.ConfigSchema,
	); err != nil {
		return result, err
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}

	data, err := read(
		ctx, artifact.Filename, artifact.Size,
	)

	if err != nil {
		return result, err
	}

	if err := verifyReleaseArtifact(
		artifact, data,
	); err != nil {
		return result, err
	}

	if err := validateReleaseELF(
		data, artifact.Arch,
	); err != nil {
		return result, err
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}

	return releaseUpdateCandidate{
		Release:   manifest.Release,
		Artifact:  artifact,
		Manifest:  manifestData,
		Signature: signature,
		Binary:    data,
	}, nil
}
