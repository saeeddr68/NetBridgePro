package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type releaseStageRequest struct {
	Store           string
	CurrentBinary   string
	CurrentSHA256   string
	ExpectedRelease string
	Update          releaseUpdateRequest
}

type releaseStageRecord struct {
	Schema           int    `json:"schema"`
	Component        string `json:"component"`
	Release          string `json:"release"`
	PreviousVersion  string `json:"previous_version"`
	CandidateVersion string `json:"candidate_version"`
	PreviousSHA256   string `json:"previous_sha256"`
	CandidateSHA256  string `json:"candidate_sha256"`
	Status           string `json:"status"`
}

func releaseDataDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func validateReleaseStore(path string) error {
	if !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return fmt.Errorf("invalid version store")
	}

	if err := checkPrivateDir(path); err != nil {
		return err
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}

	if !sameBundlePath(path, resolved) {
		return fmt.Errorf("symbolic version store rejected")
	}

	return nil
}

func stageVerifiedRelease(
	request releaseStageRequest,
	candidate releaseUpdateCandidate,
	trustedKey ed25519.PublicKey,
) (string, error) {
	artifact, err := revalidateReleaseCandidate(
		candidate,
		request.Update,
		request.ExpectedRelease,
		trustedKey,
	)
	if err != nil {
		return "", err
	}

	if err := validateReleaseStore(
		request.Store,
	); err != nil {
		return "", err
	}

	if !filepath.IsAbs(request.CurrentBinary) ||
		filepath.Clean(request.CurrentBinary) != request.CurrentBinary {
		return "", fmt.Errorf("invalid current binary path")
	}

	if err := nativeSafeParent(
		request.CurrentBinary,
	); err != nil {
		return "", err
	}

	expectedDigest, err := hex.DecodeString(
		request.CurrentSHA256,
	)
	if err != nil || len(expectedDigest) != sha256.Size {
		return "", fmt.Errorf("invalid current binary digest")
	}

	name := artifact.Component + "-" +
		artifact.Version + "-" + artifact.Arch

	destination := filepath.Join(request.Store, name)
	err = withReleaseStoreLock(request.Store,
		func() error {
			if err := validateReleaseStore(
				request.Store,
			); err != nil {
				return err
			}

			previous, err := readReleaseBuildArtifact(
				request.CurrentBinary,
			)
			if err != nil {
				return err
			}

			digest := sha256.Sum256(previous)

			if !bytes.Equal(digest[:], expectedDigest) {
				return fmt.Errorf("installed binary changed")
			}

			if err := validateReleaseELF(
				previous, artifact.Arch,
			); err != nil {
				return err
			}

			if _, err := os.Lstat(destination); err == nil {
				return fmt.Errorf("version already staged")
			} else if !os.IsNotExist(err) {
				return err
			}

			record := releaseStageRecord{
				Schema:           1,
				Component:        artifact.Component,
				Release:          candidate.Release,
				PreviousVersion:  request.Update.CurrentVersion,
				CandidateVersion: artifact.Version,
				PreviousSHA256:   releaseDataDigest(previous),
				CandidateSHA256:  artifact.SHA256,
				Status:           "staged",
			}

			recordData, err := json.MarshalIndent(
				record, "", "  ",
			)
			if err != nil {
				return err
			}

			return runNativeTransaction(
				func(tx *nativeTransaction) error {
					if err := tx.createDir(
						destination, 0700,
					); err != nil {
						return err
					}

					files := []struct {
						name string
						data []byte
					}{
						{"previous.bin", previous},
						{"candidate.bin", candidate.Binary},
						{"manifest.json", candidate.Manifest},
						{"manifest.sig", candidate.Signature},
						{"state.json", recordData},
					}

					for _, file := range files {
						path := filepath.Join(
							destination, file.name,
						)

						if err := tx.createFile(
							path, file.data, 0600,
						); err != nil {
							return err
						}

						actual, err := readReleaseBuildArtifact(path)
						if err != nil {
							return err
						}

						if !bytes.Equal(actual, file.data) {
							return fmt.Errorf("staged file verification failed")
						}
					}

					current, err := readReleaseBuildArtifact(
						request.CurrentBinary,
					)
					if err != nil {
						return err
					}

					if releaseDataDigest(current) != record.PreviousSHA256 {
						return fmt.Errorf("installed binary changed during staging")
					}

					return nil
				},
			)
		},
	)

	if err != nil {
		return "", err
	}

	return destination, nil
}
