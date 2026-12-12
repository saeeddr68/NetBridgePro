package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func releaseStorageFixture(
	t *testing.T,
) (releaseStageRequest, releaseUpdateCandidate, ed25519.PublicKey) {
	t.Helper()

	result, public := releaseAcquireFixture(t)
	var calls []string

	update := releaseAcquireRequest()

	candidate, err := acquireReleaseUpdate(
		context.Background(),
		update,
		public,
		releaseAcquireReader(result, &calls),
	)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	store := filepath.Join(dir, "versions")

	if err := os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}

	current := filepath.Join(dir, "current.bin")
	previous := releaseBuilderELF(62)
	previous[127] = 1

	if err := os.WriteFile(
		current, previous, 0700,
	); err != nil {
		t.Fatal(err)
	}

	return releaseStageRequest{
		Store:           store,
		CurrentBinary:   current,
		CurrentSHA256:   releaseDataDigest(previous),
		ExpectedRelease: candidate.Release,
		Update:          update,
	}, candidate, public
}

func TestReleaseStorageSuccess(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	before, err := os.ReadFile(request.CurrentBinary)
	if err != nil {
		t.Fatal(err)
	}

	destination, err := stageVerifiedRelease(
		request, candidate, public,
	)
	if err != nil {
		t.Fatal(err)
	}

	for name, expected := range map[string][]byte{
		"previous.bin":  before,
		"candidate.bin": candidate.Binary,
		"manifest.json": candidate.Manifest,
		"manifest.sig":  candidate.Signature,
	} {
		actual, err := os.ReadFile(
			filepath.Join(destination, name),
		)
		if err != nil || !bytes.Equal(actual, expected) {
			t.Fatal("incorrect staged file", name, err)
		}
	}

	state, err := os.ReadFile(
		filepath.Join(destination, "state.json"),
	)
	if err != nil {
		t.Fatal(err)
	}

	var record releaseStageRecord

	if err := json.Unmarshal(state, &record); err != nil {
		t.Fatal(err)
	}

	if record.Status != "staged" ||
		record.PreviousVersion != "1.0.0" ||
		record.CandidateVersion != "1.0.1" ||
		record.PreviousSHA256 != releaseDataDigest(before) ||
		record.CandidateSHA256 != candidate.Artifact.SHA256 {
		t.Fatal("incorrect version state")
	}

	after, err := os.ReadFile(request.CurrentBinary)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("live binary modified")
	}

	if _, err := os.Stat(
		filepath.Join(request.Store, ".update.lock"),
	); !os.IsNotExist(err) {
		t.Fatal("operation lock not released")
	}
}

func TestReleaseStorageDuplicate(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	destination, err := stageVerifiedRelease(
		request, candidate, public,
	)
	if err != nil {
		t.Fatal(err)
	}

	before, err := os.ReadFile(
		filepath.Join(destination, "state.json"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("existing version overwritten")
	}

	after, err := os.ReadFile(
		filepath.Join(destination, "state.json"),
	)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing version changed")
	}
}

func TestReleaseStorageStaleBinary(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	changed := releaseBuilderELF(62)
	changed[127] = 2

	if err := os.WriteFile(
		request.CurrentBinary, changed, 0700,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("stale installed binary accepted")
	}

	files, err := os.ReadDir(request.Store)
	if err != nil {
		t.Fatal(err)
	}

	for _, entry := range files {
		if entry.Name() != ".recovery.lock" {
			t.Fatalf("unexpected staging file: %s", entry.Name())
		}

		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}

		if !info.Mode().IsRegular() ||
			info.Mode().Perm() != 0600 {
			t.Fatal("invalid persistent recovery lock")
		}

		if err := verifyTestRecoveryLockPlatform(info); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReleaseStorageTampering(t *testing.T) {
	cases := map[string]func(*releaseUpdateCandidate){
		"binary": func(c *releaseUpdateCandidate) {
			c.Binary[0] ^= 1
		},
		"manifest": func(c *releaseUpdateCandidate) {
			c.Manifest[0] ^= 1
		},
		"signature": func(c *releaseUpdateCandidate) {
			c.Signature[0] ^= 1
		},
		"metadata": func(c *releaseUpdateCandidate) {
			c.Artifact.Version = "9.0.0"
		},
		"release": func(c *releaseUpdateCandidate) {
			c.Release = "v.9.0.0"
		},
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request, candidate, public :=
				releaseStorageFixture(t)

			mutate(&candidate)

			if _, err := stageVerifiedRelease(
				request, candidate, public,
			); err == nil {
				t.Fatal("tampered candidate accepted")
			}

			files, err := os.ReadDir(request.Store)
			if err != nil || len(files) != 0 {
				t.Fatal("rejected candidate left files")
			}
		})
	}
}

func TestReleaseStorageWrongTag(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	request.ExpectedRelease = "v.9.0.0"

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("incorrect release tag accepted")
	}
}

func TestReleaseStorageWrongKey(t *testing.T) {
	request, candidate, _ :=
		releaseStorageFixture(t)

	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := stageVerifiedRelease(
		request, candidate, other,
	); err == nil {
		t.Fatal("untrusted candidate accepted")
	}
}

func TestReleaseStorageDowngrade(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	request.Update.CurrentVersion = "2.0.0"

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("downgrade accepted")
	}
}

func TestReleaseStorageLocked(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	lock := filepath.Join(request.Store, ".update.lock")
	marker := []byte("existing operation")

	if err := os.WriteFile(lock, marker, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("concurrent update accepted")
	}

	actual, err := os.ReadFile(lock)
	if err != nil || !bytes.Equal(actual, marker) {
		t.Fatal("existing operation lock modified")
	}
}

func TestReleaseStorageSymlink(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	link := filepath.Join(
		filepath.Dir(request.Store), "linked-store",
	)

	if err := os.Symlink(request.Store, link); err != nil {
		t.Skip("symbolic links unavailable")
	}

	request.Store = link

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("symbolic version store accepted")
	}
}

func TestReleaseStorageInvalidDigest(t *testing.T) {
	request, candidate, public :=
		releaseStorageFixture(t)

	request.CurrentSHA256 = "invalid"

	if _, err := stageVerifiedRelease(
		request, candidate, public,
	); err == nil {
		t.Fatal("invalid current digest accepted")
	}
}
