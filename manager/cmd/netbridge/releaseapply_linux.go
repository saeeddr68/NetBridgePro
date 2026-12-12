package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func atomicReleaseReplaceLinux(
	path string,
	expectedSHA256 string,
	data []byte,
) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root privileges required")
	}

	if !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return fmt.Errorf("invalid binary path")
	}

	if len(data) == 0 ||
		int64(len(data)) > releaseArtifactLimit {
		return fmt.Errorf("invalid replacement size")
	}

	if err := managedTrustedFile(path, true); err != nil {
		return err
	}

	previous, err := readReleaseBuildArtifact(path)
	if err != nil {
		return err
	}

	if releaseDataDigest(previous) != expectedSHA256 {
		return fmt.Errorf("replacement digest conflict")
	}

	parent := filepath.Dir(path)

	file, err := os.CreateTemp(
		parent, ".netbridge-update-*",
	)
	if err != nil {
		return err
	}

	temporary := file.Name()

	defer os.Remove(temporary)
	defer file.Close()

	if _, err := file.Write(data); err != nil {
		return err
	}

	if err := file.Chmod(0755); err != nil {
		return err
	}

	if err := file.Sync(); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	staged, err := readReleaseBuildArtifact(temporary)
	if err != nil {
		return err
	}

	if releaseDataDigest(staged) != releaseDataDigest(data) {
		return fmt.Errorf("temporary binary digest mismatch")
	}

	if err := managedTrustedFile(path, true); err != nil {
		return err
	}

	current, err := readReleaseBuildArtifact(path)
	if err != nil {
		return err
	}

	if releaseDataDigest(current) != expectedSHA256 {
		return fmt.Errorf("binary changed before replacement")
	}

	directory, err := os.Open(parent)
	if err != nil {
		return err
	}

	defer directory.Close()

	if err := os.Rename(temporary, path); err != nil {
		return err
	}

	syncErr := directory.Sync()

	installed, readErr := readReleaseBuildArtifact(path)
	if readErr != nil {
		return errors.Join(syncErr, readErr)
	}

	if releaseDataDigest(installed) != releaseDataDigest(data) {
		return errors.Join(
			syncErr,
			fmt.Errorf("installed binary digest mismatch"),
		)
	}

	return syncErr
}
