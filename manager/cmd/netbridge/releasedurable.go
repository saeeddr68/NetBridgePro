package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type releaseDurableBackend struct {
	Apply   releaseApplyBackend
	Lock    func(string, func() error) error
	Persist func(string, releaseJournal, bool) error
	Sync    func(string) error
}

func validateReleaseDurableBackend(
	backend releaseDurableBackend,
) error {
	if backend.Apply.Replace == nil ||
		backend.Apply.Validate == nil ||
		backend.Apply.Activate == nil ||
		backend.Apply.Health == nil ||
		backend.Lock == nil ||
		backend.Persist == nil ||
		backend.Sync == nil {
		return fmt.Errorf("incomplete durable backend")
	}
	return nil
}

func validateDurableRequest(
	request releaseStageRequest,
	directory string,
) error {
	if err := validateReleaseStore(request.Store); err != nil {
		return err
	}

	if err := validateReleaseStore(directory); err != nil {
		return err
	}

	if !sameBundlePath(filepath.Dir(directory), request.Store) {
		return fmt.Errorf("invalid recovery directory")
	}

	if !filepath.IsAbs(request.CurrentBinary) ||
		filepath.Clean(request.CurrentBinary) != request.CurrentBinary {
		return fmt.Errorf("invalid installed binary path")
	}

	return nativeSafeParent(request.CurrentBinary)
}

func durableInstalledDigest(path string) (string, error) {
	data, err := readReleaseBuildArtifact(path)
	if err != nil {
		return "", err
	}
	return releaseDataDigest(data), nil
}

func persistDurablePhase(
	directory string,
	j *releaseJournal,
	phase string,
	backend releaseDurableBackend,
) error {
	next, err := advanceReleaseJournal(*j, phase)
	if err != nil {
		return err
	}

	if err := backend.Persist(directory, next, false); err != nil {
		return err
	}

	*j = next
	return nil
}

func readDurableJournal(
	request releaseStageRequest,
	directory string,
	stage verifiedReleaseStage,
) (releaseJournal, error) {
	var empty releaseJournal

	data, err := readPrivateFile(
		filepath.Join(directory, "journal.json"), 16384,
	)
	if err != nil {
		return empty, err
	}

	j, err := decodeReleaseJournal(data)
	if err != nil {
		return empty, err
	}

	if err := validateReleaseJournal(
		j, request, directory, stage,
	); err != nil {
		return empty, err
	}

	return j, nil
}

func durableVerifyInstalled(
	request releaseStageRequest,
	expected string,
	backend releaseDurableBackend,
	activate bool,
) error {
	actual, err := durableInstalledDigest(request.CurrentBinary)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("installed binary digest conflict")
	}

	if err := backend.Apply.Validate(
		request.CurrentBinary,
	); err != nil {
		return err
	}

	if activate {
		if err := backend.Apply.Activate(); err != nil {
			return err
		}
	}

	if err := backend.Apply.Health(); err != nil {
		return err
	}

	actual, err = durableInstalledDigest(request.CurrentBinary)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("binary changed during health check")
	}

	return nil
}

func recoverDurableReleaseLocked(
	request releaseStageRequest,
	directory string,
	stage verifiedReleaseStage,
	j releaseJournal,
	backend releaseDurableBackend,
) (string, error) {
	actual, err := durableInstalledDigest(request.CurrentBinary)
	if err != nil {
		return "recovery-required", err
	}

	decision, err := releaseRecoveryDecision(j, actual)
	if err != nil {
		return "recovery-required", err
	}

	switch decision {
	case "verify-committed":
		if err := durableVerifyInstalled(
			request, j.CandidateSHA256, backend, false,
		); err != nil {
			return "recovery-required", err
		}
		return "committed", nil

	case "verify-restored":
		if err := durableVerifyInstalled(
			request, j.PreviousSHA256, backend, false,
		); err != nil {
			return "recovery-required", err
		}
		return "rolled-back", nil
	}

	originalPhase := j.Phase

	if j.Phase != "rolling-back" {
		if err := persistDurablePhase(
			directory, &j, "rolling-back", backend,
		); err != nil {
			return "recovery-required", err
		}
	}

	if decision == "restore-previous" {
		if err := backend.Apply.Replace(
			request.CurrentBinary,
			j.CandidateSHA256,
			stage.Previous,
		); err != nil {
			return "recovery-required", err
		}
	}

	// A prepared transaction has not replaced the binary.
	// Other incomplete phases may require service reactivation.
	activate := originalPhase != "prepared"

	if err := durableVerifyInstalled(
		request, j.PreviousSHA256, backend, activate,
	); err != nil {
		return "recovery-required", err
	}

	if err := persistDurablePhase(
		directory, &j, "rolled-back", backend,
	); err != nil {
		return "recovery-required", err
	}

	return "rolled-back", nil
}

func recoverDurableRelease(
	request releaseStageRequest,
	directory string,
	trustedKey ed25519.PublicKey,
	backend releaseDurableBackend,
) (string, error) {
	status := "recovery-required"

	if err := validateReleaseDurableBackend(backend); err != nil {
		return status, err
	}

	if err := validateDurableRequest(request, directory); err != nil {
		return status, err
	}

	err := backend.Lock(request.Store, func() error {
		stage, err := loadVerifiedReleaseStage(
			request, directory, trustedKey,
		)
		if err != nil {
			return err
		}

		j, err := readDurableJournal(
			request, directory, stage,
		)
		if err != nil {
			return err
		}

		status, err = recoverDurableReleaseLocked(
			request, directory, stage, j, backend,
		)
		return err
	})

	return status, err
}

func applyDurableRelease(
	request releaseStageRequest,
	directory string,
	trustedKey ed25519.PublicKey,
	backend releaseDurableBackend,
) (string, error) {
	status := "not-applied"

	if err := validateReleaseDurableBackend(backend); err != nil {
		return status, err
	}

	if err := validateDurableRequest(request, directory); err != nil {
		return status, err
	}

	err := backend.Lock(request.Store, func() error {
		if err := guardPendingReleaseStages(request.Store, directory); err != nil {
			return err
		}
		stage, err := loadVerifiedReleaseStage(
			request, directory, trustedKey,
		)
		if err != nil {
			return err
		}

		path := filepath.Join(directory, "journal.json")

		if _, err := os.Lstat(path); err == nil {
			status = "recovery-required"
			return fmt.Errorf("existing journal; inspect recovery first")
		} else if !os.IsNotExist(err) {
			return err
		}

		j, err := newReleaseJournal(request, directory, stage)
		if err != nil {
			return err
		}

		if err := durableVerifyInstalled(
			request, j.PreviousSHA256, backend, false,
		); err != nil {
			return err
		}

		// Staged files were individually synced by the stage writer.
		// Persist their directory entries before starting mutation.
		if err := backend.Sync(directory); err != nil {
			return err
		}
		if err := backend.Sync(request.Store); err != nil {
			return err
		}

		status = "recovery-required"

		if err := backend.Persist(directory, j, true); err != nil {
			return err
		}

		rollback := func(cause error) error {
			// Reload the persisted journal instead of trusting memory.
			saved, err := readDurableJournal(
				request, directory, stage,
			)
			if err != nil {
				return errors.Join(cause, err)
			}

			status, err = recoverDurableReleaseLocked(
				request, directory, stage, saved, backend,
			)

			return errors.Join(cause, err)
		}

		if err := persistDurablePhase(
			directory, &j, "replacing", backend,
		); err != nil {
			return err
		}

		if err := backend.Apply.Replace(
			request.CurrentBinary,
			j.PreviousSHA256,
			stage.Candidate.Binary,
		); err != nil {
			return rollback(err)
		}

		actual, err := durableInstalledDigest(request.CurrentBinary)
		if err != nil || actual != j.CandidateSHA256 {
			return rollback(errors.Join(
				err, fmt.Errorf("candidate digest mismatch"),
			))
		}

		if err := backend.Apply.Validate(
			request.CurrentBinary,
		); err != nil {
			return rollback(err)
		}

		if err := persistDurablePhase(
			directory, &j, "activating", backend,
		); err != nil {
			return err
		}

		if err := backend.Apply.Activate(); err != nil {
			return rollback(err)
		}

		if err := persistDurablePhase(
			directory, &j, "checking", backend,
		); err != nil {
			return err
		}

		if err := backend.Apply.Health(); err != nil {
			return rollback(err)
		}

		actual, err = durableInstalledDigest(request.CurrentBinary)
		if err != nil || actual != j.CandidateSHA256 {
			return rollback(errors.Join(
				err, fmt.Errorf("final candidate digest mismatch"),
			))
		}

		if err := persistDurablePhase(
			directory, &j, "committed", backend,
		); err != nil {
			return err
		}

		status = "committed"
		return nil
	})

	return status, err
}
