package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"path/filepath"
)

type releaseApplyBackend struct {
	Replace  func(string, string, []byte) error
	Validate func(string) error
	Activate func() error
	Health   func() error
}

type releaseApplyResult struct {
	Status          string
	PreviousSHA256  string
	CandidateSHA256 string
}

func applyVerifiedRelease(
	request releaseStageRequest,
	directory string,
	trustedKey ed25519.PublicKey,
	backend releaseApplyBackend,
) (releaseApplyResult, error) {
	result := releaseApplyResult{
		Status: "not-applied",
	}

	if backend.Replace == nil ||
		backend.Validate == nil ||
		backend.Activate == nil ||
		backend.Health == nil {
		return result, fmt.Errorf("incomplete update backend")
	}

	if err := validateReleaseStore(request.Store); err != nil {
		return result, err
	}

	if !filepath.IsAbs(request.CurrentBinary) ||
		filepath.Clean(request.CurrentBinary) != request.CurrentBinary {
		return result, fmt.Errorf("invalid installed binary path")
	}

	if err := nativeSafeParent(
		request.CurrentBinary,
	); err != nil {
		return result, err
	}

	err := withReleaseStoreLock(request.Store, func() error {
		stage, err := loadVerifiedReleaseStage(
			request, directory, trustedKey,
		)
		if err != nil {
			return err
		}

		result.PreviousSHA256 = stage.Record.PreviousSHA256
		result.CandidateSHA256 = stage.Record.CandidateSHA256

		currentDigest := func() (string, error) {
			data, err := readReleaseBuildArtifact(
				request.CurrentBinary,
			)
			if err != nil {
				return "", err
			}
			return releaseDataDigest(data), nil
		}

		before, err := currentDigest()
		if err != nil {
			return err
		}

		if before != result.PreviousSHA256 {
			return fmt.Errorf("installed binary changed")
		}

		if err := backend.Health(); err != nil {
			return fmt.Errorf("pre-update health failed: %w", err)
		}

		rollback := func(cause error) error {
			result.Status = "recovery-required"

			actual, err := currentDigest()
			if err != nil {
				return errors.Join(cause, err)
			}

			if actual != result.CandidateSHA256 {
				return errors.Join(
					cause,
					fmt.Errorf("rollback conflict: binary changed"),
				)
			}

			if err := backend.Replace(
				request.CurrentBinary,
				result.CandidateSHA256,
				stage.Previous,
			); err != nil {
				return errors.Join(
					cause,
					fmt.Errorf("rollback replacement: %w", err),
				)
			}

			restored, err := currentDigest()
			if err != nil ||
				restored != result.PreviousSHA256 {
				return errors.Join(
					cause, err,
					fmt.Errorf("rollback digest mismatch"),
				)
			}

			if err := backend.Validate(
				request.CurrentBinary,
			); err != nil {
				return errors.Join(cause, err)
			}

			if err := backend.Activate(); err != nil {
				return errors.Join(cause, err)
			}

			if err := backend.Health(); err != nil {
				return errors.Join(cause, err)
			}

			result.Status = "rolled-back"
			return cause
		}

		replaceErr := backend.Replace(
			request.CurrentBinary,
			result.PreviousSHA256,
			stage.Candidate.Binary,
		)

		actual, digestErr := currentDigest()

		if digestErr != nil {
			result.Status = "recovery-required"
			return errors.Join(replaceErr, digestErr)
		}

		if replaceErr != nil {
			switch actual {
			case result.PreviousSHA256:
				return replaceErr
			case result.CandidateSHA256:
				return rollback(replaceErr)
			default:
				result.Status = "recovery-required"
				return errors.Join(
					replaceErr,
					fmt.Errorf("unexpected installed binary"),
				)
			}
		}

		if actual != result.CandidateSHA256 {
			result.Status = "recovery-required"
			return fmt.Errorf("replacement digest mismatch")
		}

		if err := backend.Validate(
			request.CurrentBinary,
		); err != nil {
			return rollback(err)
		}

		if err := backend.Activate(); err != nil {
			return rollback(err)
		}

		if err := backend.Health(); err != nil {
			return rollback(err)
		}

		finalDigest, err := currentDigest()
		if err != nil ||
			finalDigest != result.CandidateSHA256 {
			result.Status = "recovery-required"
			return errors.Join(
				err,
				fmt.Errorf("final binary digest mismatch"),
			)
		}

		result.Status = "applied"
		return nil
	})

	return result, err
}
