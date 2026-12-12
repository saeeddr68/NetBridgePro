package main

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Bind process health to the expected executable digest.
// The digest changes only after successful validation of
// an explicitly permitted executable.
func bindReleaseProcessHealth(
	backend releaseApplyBackend,
	previous string,
	candidate string,
	read releaseProcessReader,
	wait func(time.Duration),
) (releaseApplyBackend, error) {
	for _, digest := range []string{
		previous, candidate,
	} {
		raw, err := hex.DecodeString(digest)

		if err != nil ||
			len(raw) != 32 ||
			digest != strings.ToLower(digest) {
			return backend, fmt.Errorf(
				"invalid release identity",
			)
		}
	}

	if previous == candidate ||
		backend.Validate == nil ||
		backend.Activate == nil ||
		backend.Replace == nil ||
		backend.Health == nil ||
		read == nil ||
		wait == nil {
		return backend, fmt.Errorf(
			"invalid release health backend",
		)
	}

	expected := previous

	originalValidate := backend.Validate
	originalHealth := backend.Health

	backend.Validate = func(path string) error {
		data, err := readReleaseBuildArtifact(path)

		if err != nil {
			return err
		}

		digest := releaseDataDigest(data)

		if digest != previous &&
			digest != candidate {
			return fmt.Errorf(
				"unknown executable identity",
			)
		}

		if err := originalValidate(path); err != nil {
			return err
		}

		after, err := readReleaseBuildArtifact(path)

		if err != nil {
			return err
		}

		if releaseDataDigest(after) != digest {
			return fmt.Errorf(
				"executable changed during validation",
			)
		}

		expected = digest

		return nil
	}

	backend.Health = func() error {
		if err := originalHealth(); err != nil {
			return err
		}

		return verifyReleaseProcessHealth(
			expected, 5, read, wait,
		)
	}

	return backend, nil
}
