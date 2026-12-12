package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func releaseDurableTestBackend() releaseDurableBackend {
	return releaseDurableBackend{
		Apply: releaseTestBackend(),
		Lock: func(store string, work func() error) error {
			return nativeWithInstallLock(
				filepath.Join(store, ".test-recovery.lock"),
				work,
			)
		},
		Sync: func(string) error { return nil },
		Persist: func(
			directory string,
			j releaseJournal,
			initial bool,
		) error {
			path := filepath.Join(directory, "journal.json")

			if initial {
				if _, err := os.Lstat(path); err == nil {
					return fmt.Errorf("journal already exists")
				} else if !os.IsNotExist(err) {
					return err
				}
			} else {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}

				old, err := decodeReleaseJournal(data)
				if err != nil {
					return err
				}

				expected, err := advanceReleaseJournal(old, j.Phase)
				if err != nil || expected != j {
					return fmt.Errorf("invalid transition")
				}
			}

			data, err := encodeReleaseJournal(j)
			if err != nil {
				return err
			}

			return os.WriteFile(path, data, 0600)
		},
	}
}

func TestReleaseDurableSuccess(t *testing.T) {
	request, directory, public := releaseApplyFixture(t)
	backend := releaseDurableTestBackend()

	status, err := applyDurableRelease(
		request, directory, public, backend,
	)

	if err != nil || status != "committed" {
		t.Fatal(status, err)
	}

	status, err = recoverDurableRelease(
		request, directory, public, backend,
	)

	if err != nil || status != "committed" {
		t.Fatal(status, err)
	}

	if _, err := applyDurableRelease(
		request, directory, public, backend,
	); err == nil {
		t.Fatal("duplicate transaction accepted")
	}
}

func TestReleaseDurableHealthRollback(t *testing.T) {
	request, directory, public := releaseApplyFixture(t)
	backend := releaseDurableTestBackend()

	checks := 0

	backend.Apply.Health = func() error {
		checks++
		if checks == 2 {
			return fmt.Errorf("candidate unhealthy")
		}
		return nil
	}

	status, err := applyDurableRelease(
		request, directory, public, backend,
	)

	if err == nil || status != "rolled-back" {
		t.Fatal(status, err)
	}

	actual, err := durableInstalledDigest(request.CurrentBinary)
	if err != nil || actual != request.CurrentSHA256 {
		t.Fatal("previous binary not restored", err)
	}
}

func TestReleaseDurableInterrupted(t *testing.T) {
	for _, phase := range []string{
		"activating", "checking", "committed",
	} {
		t.Run(phase, func(t *testing.T) {
			request, directory, public := releaseApplyFixture(t)
			backend := releaseDurableTestBackend()
			persist := backend.Persist

			backend.Persist = func(
				dir string, j releaseJournal, initial bool,
			) error {
				if j.Phase == phase {
					return fmt.Errorf("simulated interruption")
				}
				return persist(dir, j, initial)
			}

			status, err := applyDurableRelease(
				request, directory, public, backend,
			)

			if err == nil || status != "recovery-required" {
				t.Fatal(status, err)
			}

			backend.Persist = persist

			status, err = recoverDurableRelease(
				request, directory, public, backend,
			)

			if err != nil || status != "rolled-back" {
				t.Fatal(status, err)
			}

			actual, err := durableInstalledDigest(
				request.CurrentBinary,
			)

			if err != nil || actual != request.CurrentSHA256 {
				t.Fatal("recovery digest mismatch", err)
			}

			status, err = recoverDurableRelease(
				request, directory, public, backend,
			)

			if err != nil || status != "rolled-back" {
				t.Fatal("repeat recovery failed", status, err)
			}
		})
	}
}

func TestReleaseDurableUnknownBinary(t *testing.T) {
	request, directory, public := releaseApplyFixture(t)
	backend := releaseDurableTestBackend()

	unknown := []byte("external modification")

	backend.Apply.Activate = func() error {
		if err := os.WriteFile(
			request.CurrentBinary, unknown, 0700,
		); err != nil {
			return err
		}
		return fmt.Errorf("activation conflict")
	}

	status, err := applyDurableRelease(
		request, directory, public, backend,
	)

	if err == nil || status != "recovery-required" {
		t.Fatal(status, err)
	}

	backend.Apply.Replace = func(string, string, []byte) error {
		t.Fatal("unknown binary reached replacement")
		return nil
	}

	if _, err := recoverDurableRelease(
		request, directory, public, backend,
	); err == nil {
		t.Fatal("unknown binary accepted")
	}

	data, err := os.ReadFile(request.CurrentBinary)
	if err != nil || string(data) != string(unknown) {
		t.Fatal("external binary overwritten")
	}
}

func TestReleaseDurableJournalFailure(t *testing.T) {
	request, directory, public := releaseApplyFixture(t)
	backend := releaseDurableTestBackend()

	backend.Persist = func(
		string, releaseJournal, bool,
	) error {
		return fmt.Errorf("journal write failed")
	}

	backend.Apply.Replace = func(string, string, []byte) error {
		t.Fatal("replacement without durable journal")
		return nil
	}

	if _, err := applyDurableRelease(
		request, directory, public, backend,
	); err == nil {
		t.Fatal("journal failure ignored")
	}

	actual, err := durableInstalledDigest(request.CurrentBinary)
	if err != nil || actual != request.CurrentSHA256 {
		t.Fatal("binary changed", err)
	}
}

func TestReleaseDurableTamperedJournal(t *testing.T) {
	request, directory, public := releaseApplyFixture(t)
	backend := releaseDurableTestBackend()

	if _, err := applyDurableRelease(
		request, directory, public, backend,
	); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(directory, "journal.json")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	j, err := decodeReleaseJournal(data)
	if err != nil {
		t.Fatal(err)
	}

	j.PreviousSHA256 = j.CandidateSHA256

	data, err = encodeReleaseJournal(j)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	backend.Apply.Replace = func(string, string, []byte) error {
		t.Fatal("tampered journal reached replacement")
		return nil
	}

	if _, err := recoverDurableRelease(
		request, directory, public, backend,
	); err == nil {
		t.Fatal("tampered journal accepted")
	}
}
