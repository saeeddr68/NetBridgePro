package main

import (
	"crypto/ed25519"
	"fmt"
)

func revalidateReleaseCandidate(
	candidate releaseUpdateCandidate,
	request releaseUpdateRequest,
	expectedRelease string,
	trustedKey ed25519.PublicKey,
) (signedReleaseArtifact, error) {
	var empty signedReleaseArtifact

	manifest, err := verifySignedReleaseManifest(
		candidate.Manifest,
		candidate.Signature,
		trustedKey,
	)
	if err != nil {
		return empty, err
	}

	if expectedRelease == "" ||
		manifest.Release != expectedRelease ||
		candidate.Release != manifest.Release {
		return empty, fmt.Errorf("release tag mismatch")
	}

	artifact, err := selectSignedReleaseArtifact(
		manifest,
		request.Component,
		request.OS,
		request.Arch,
	)
	if err != nil {
		return empty, err
	}

	if artifact != candidate.Artifact {
		return empty, fmt.Errorf("candidate metadata mismatch")
	}

	if err := checkReleaseCompatibility(
		artifact,
		request.CurrentVersion,
		request.Protocol,
		request.ConfigSchema,
	); err != nil {
		return empty, err
	}

	if err := verifyReleaseArtifact(
		artifact, candidate.Binary,
	); err != nil {
		return empty, err
	}

	if err := validateReleaseELF(
		candidate.Binary, artifact.Arch,
	); err != nil {
		return empty, err
	}

	return artifact, nil
}
