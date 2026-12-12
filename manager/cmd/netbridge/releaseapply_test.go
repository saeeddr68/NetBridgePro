package main

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func releaseApplyFixture(
	t *testing.T,
) (releaseStageRequest, string, ed25519.PublicKey) {
	t.Helper()

	request, candidate, public :=
		releaseStorageFixture(t)

	directory, err := stageVerifiedRelease(
		request, candidate, public,
	)
	if err != nil {
		t.Fatal(err)
	}

	return request, directory, public
}

func releaseTestReplace(
	path string,
	expected string,
	data []byte,
) error {
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	if releaseDataDigest(current) != expected {
		return fmt.Errorf("digest conflict")
	}

	return os.WriteFile(path, data, 0700)
}

func releaseTestBackend() releaseApplyBackend {
	return releaseApplyBackend{
		Replace:  releaseTestReplace,
		Validate: func(string) error { return nil },
		Activate: func() error { return nil },
		Health:   func() error { return nil },
	}
}

func TestReleaseApplySuccess(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()

	activations := 0
	checks := 0

	backend.Activate = func() error {
		activations++
		return nil
	}

	backend.Health = func() error {
		checks++
		return nil
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)
	if err != nil {
		t.Fatal(err)
	}

	if result.Status != "applied" ||
		activations != 1 || checks != 2 {
		t.Fatal("incorrect update result")
	}

	current, err := os.ReadFile(request.CurrentBinary)
	if err != nil ||
		releaseDataDigest(current) != result.CandidateSHA256 {
		t.Fatal("incorrect installed binary")
	}
}

func TestReleaseApplyHealthRollback(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()
	checks := 0
	activations := 0

	backend.Health = func() error {
		checks++
		if checks == 2 {
			return fmt.Errorf("new version unhealthy")
		}
		return nil
	}

	backend.Activate = func() error {
		activations++
		return nil
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil ||
		result.Status != "rolled-back" ||
		activations != 2 {
		t.Fatal("rollback failed", result, err)
	}

	current, err := os.ReadFile(request.CurrentBinary)
	if err != nil ||
		releaseDataDigest(current) != request.CurrentSHA256 {
		t.Fatal("previous binary not restored")
	}
}

func TestReleaseApplyActivationRollback(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()
	activations := 0

	backend.Activate = func() error {
		activations++
		if activations == 1 {
			return fmt.Errorf("activation failed")
		}
		return nil
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil || result.Status != "rolled-back" {
		t.Fatal("activation rollback failed")
	}
}

func TestReleaseApplyValidationRollback(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()
	checks := 0

	backend.Validate = func(string) error {
		checks++
		if checks == 1 {
			return fmt.Errorf("candidate validation failed")
		}
		return nil
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil || result.Status != "rolled-back" {
		t.Fatal("validation rollback failed")
	}
}

func TestReleaseApplyPreHealthFailure(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()

	backend.Health = func() error {
		return fmt.Errorf("existing service unhealthy")
	}

	backend.Replace = func(string, string, []byte) error {
		t.Fatal("replacement must not execute")
		return nil
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil || result.Status != "not-applied" {
		t.Fatal("pre-health guard failed")
	}
}

func TestReleaseApplyTamperedStage(t *testing.T) {
	for _, name := range []string{
		"candidate.bin",
		"previous.bin",
		"manifest.json",
		"manifest.sig",
		"state.json",
	} {
		t.Run(name, func(t *testing.T) {
			request, directory, public :=
				releaseApplyFixture(t)

			path := filepath.Join(directory, name)

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			data[0] ^= 1

			if err := os.WriteFile(
				path, data, 0600,
			); err != nil {
				t.Fatal(err)
			}

			backend := releaseTestBackend()

			backend.Replace = func(string, string, []byte) error {
				t.Fatal("tampered stage reached replacement")
				return nil
			}

			if _, err := applyVerifiedRelease(
				request, directory, public, backend,
			); err == nil {
				t.Fatal("tampered stage accepted")
			}
		})
	}
}

func TestReleaseApplyRecoveryFailure(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()
	calls := 0

	backend.Replace = func(
		path, expected string, data []byte,
	) error {
		calls++

		if calls == 2 {
			return fmt.Errorf("rollback write failed")
		}

		return releaseTestReplace(path, expected, data)
	}

	backend.Activate = func() error {
		return fmt.Errorf("activation failed")
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil ||
		result.Status != "recovery-required" {
		t.Fatal("recovery failure not reported")
	}
}

func TestReleaseApplyRollbackConflict(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()

	external := []byte("external replacement")

	backend.Activate = func() error {
		if err := os.WriteFile(
			request.CurrentBinary, external, 0700,
		); err != nil {
			return err
		}
		return fmt.Errorf("external modification")
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil ||
		result.Status != "recovery-required" {
		t.Fatal("rollback conflict not detected")
	}

	current, err := os.ReadFile(request.CurrentBinary)
	if err != nil || string(current) != string(external) {
		t.Fatal("external modification overwritten")
	}
}

func TestReleaseApplyPartialReplacement(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()
	calls := 0

	backend.Replace = func(
		path, expected string, data []byte,
	) error {
		calls++

		if err := releaseTestReplace(
			path, expected, data,
		); err != nil {
			return err
		}

		if calls == 1 {
			return fmt.Errorf("post-rename sync failed")
		}

		return nil
	}

	result, err := applyVerifiedRelease(
		request, directory, public, backend,
	)

	if err == nil || result.Status != "rolled-back" {
		t.Fatal("partial replacement not recovered")
	}
}

func TestReleaseApplyStaleBinary(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	if err := os.WriteFile(
		request.CurrentBinary,
		[]byte("changed binary"),
		0700,
	); err != nil {
		t.Fatal(err)
	}

	backend := releaseTestBackend()

	backend.Replace = func(string, string, []byte) error {
		t.Fatal("stale binary reached replacement")
		return nil
	}

	if _, err := applyVerifiedRelease(
		request, directory, public, backend,
	); err == nil {
		t.Fatal("stale binary accepted")
	}
}

func TestReleaseApplyDuplicate(t *testing.T) {
	request, directory, public :=
		releaseApplyFixture(t)

	backend := releaseTestBackend()

	if _, err := applyVerifiedRelease(
		request, directory, public, backend,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := applyVerifiedRelease(
		request, directory, public, backend,
	); err == nil {
		t.Fatal("same transaction applied twice")
	}
}
