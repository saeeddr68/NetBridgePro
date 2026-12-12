package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
)

type verifiedReleaseStage struct {
	Record    releaseStageRecord
	Previous  []byte
	Candidate releaseUpdateCandidate
}

func loadVerifiedReleaseStage(
	request releaseStageRequest,
	directory string,
	trustedKey ed25519.PublicKey,
) (verifiedReleaseStage, error) {
	var result verifiedReleaseStage

	if err := validateReleaseStore(request.Store); err != nil {
		return result, err
	}

	if err := validateReleaseStore(directory); err != nil {
		return result, err
	}

	if !sameBundlePath(
		filepath.Dir(directory), request.Store,
	) {
		return result, fmt.Errorf("invalid staged directory")
	}

	state, err := readPrivateFile(
		filepath.Join(directory, "state.json"), 16384,
	)
	if err != nil {
		return result, err
	}

	if err := rejectReleaseDuplicateKeys(state); err != nil {
		return result, err
	}

	var record releaseStageRecord

	decoder := json.NewDecoder(bytes.NewReader(state))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&record); err != nil {
		return result, err
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return result, fmt.Errorf("invalid staged state")
	}

	if record.Schema != 1 ||
		record.Status != "staged" ||
		record.Component != request.Update.Component ||
		record.Release != request.ExpectedRelease ||
		record.PreviousVersion != request.Update.CurrentVersion {
		return result, fmt.Errorf("staged state mismatch")
	}

	manifest, err := readPrivateFile(
		filepath.Join(directory, "manifest.json"),
		releaseManifestLimit,
	)
	if err != nil {
		return result, err
	}

	signature, err := readPrivateFile(
		filepath.Join(directory, "manifest.sig"),
		ed25519.SignatureSize,
	)
	if err != nil {
		return result, err
	}

	signed, err := verifySignedReleaseManifest(
		manifest, signature, trustedKey,
	)
	if err != nil {
		return result, err
	}

	artifact, err := selectSignedReleaseArtifact(
		signed,
		request.Update.Component,
		request.Update.OS,
		request.Update.Arch,
	)
	if err != nil {
		return result, err
	}

	expectedDirectory := artifact.Component + "-" +
		artifact.Version + "-" + artifact.Arch

	if filepath.Base(directory) != expectedDirectory {
		return result, fmt.Errorf("staged directory mismatch")
	}

	binary, err := readPrivateFile(
		filepath.Join(directory, "candidate.bin"),
		releaseArtifactLimit,
	)
	if err != nil {
		return result, err
	}

	candidate := releaseUpdateCandidate{
		Release:   signed.Release,
		Artifact:  artifact,
		Manifest:  manifest,
		Signature: signature,
		Binary:    binary,
	}

	if _, err := revalidateReleaseCandidate(
		candidate,
		request.Update,
		request.ExpectedRelease,
		trustedKey,
	); err != nil {
		return result, err
	}

	previous, err := readPrivateFile(
		filepath.Join(directory, "previous.bin"),
		releaseArtifactLimit,
	)
	if err != nil {
		return result, err
	}

	if record.CandidateVersion != artifact.Version ||
		record.CandidateSHA256 != artifact.SHA256 ||
		record.PreviousSHA256 != releaseDataDigest(previous) ||
		record.PreviousSHA256 != request.CurrentSHA256 {
		return result, fmt.Errorf("staged binary digest mismatch")
	}

	if err := validateReleaseELF(
		previous, artifact.Arch,
	); err != nil {
		return result, err
	}

	return verifiedReleaseStage{
		Record:    record,
		Previous:  previous,
		Candidate: candidate,
	}, nil
}
