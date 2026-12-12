package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseSharedLockLinux(t *testing.T) {
	crashRuntimeGuard(t)

	request, directory, public :=
		releaseApplyFixture(t)

	called := false

	err := withReleaseStoreLock(
		request.Store,
		func() error {
			if err := withReleaseStoreLock(
				request.Store,
				func() error {
					called = true
					return nil
				},
			); err == nil {
				t.Fatal("nested lock accepted")
			}

			if _, err := applyVerifiedRelease(
				request, directory, public,
				releaseTestBackend(),
			); err == nil {
				t.Fatal("legacy apply bypass")
			}

			backend := crashRuntimeBackend()

			if _, err := applyDurableRelease(
				request, directory, public, backend,
			); err == nil {
				t.Fatal("durable apply bypass")
			}

			if _, err := recoverDurableRelease(
				request, directory, public, backend,
			); err == nil {
				t.Fatal("recovery bypass")
			}

			return nil
		},
	)

	if err != nil || called {
		t.Fatal("shared lock failed", err)
	}

	path := filepath.Join(
		request.Store, ".recovery.lock",
	)

	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := verifyTestRecoveryLockPlatform(before); err != nil {
		t.Fatal(err)
	}

	if err := withReleaseStoreLock(
		request.Store,
		func() error { return nil },
	); err != nil {
		t.Fatal(err)
	}

	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("lock inode changed", err)
	}

	legacy := filepath.Join(
		request.Store, ".update.lock",
	)

	if err := os.WriteFile(
		legacy, []byte("legacy"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := withReleaseStoreLock(
		request.Store,
		func() error {
			t.Fatal("legacy lock bypass")
			return nil
		},
	); err == nil {
		t.Fatal("legacy lock accepted")
	}

	if _, err := os.Lstat(legacy); err != nil {
		t.Fatal("legacy lock removed", err)
	}

	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}

	if err := withReleaseStoreLock(
		request.Store,
		func() error { return nil },
	); err != nil {
		t.Fatal("lock reuse failed", err)
	}

	t.Log("Shared lock security: PASS")
}
