package main

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
)

func exportSignedRelease(
	result releaseBuildResult,
	public ed25519.PublicKey,
	destination string,
) error {
	if !filepath.IsAbs(destination) ||
		filepath.Clean(destination) != destination {
		return fmt.Errorf("invalid release destination")
	}

	manifest, err := verifySignedReleaseManifest(
		result.Manifest,
		result.Signature,
		public,
	)

	if err != nil {
		return err
	}

	if len(result.Artifacts) != len(manifest.Artifacts) {
		return fmt.Errorf("artifact inventory mismatch")
	}

	for _, artifact := range manifest.Artifacts {
		data, exists := result.Artifacts[artifact.Filename]

		if !exists {
			return fmt.Errorf("missing release artifact")
		}

		if err := verifyReleaseArtifact(
			artifact, data,
		); err != nil {
			return err
		}

		if err := validateReleaseELF(
			data, artifact.Arch,
		); err != nil {
			return err
		}
	}

	if err := nativeSafeParent(destination); err != nil {
		return err
	}

	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("release destination already exists")
	} else if !os.IsNotExist(err) {
		return err
	}

	return runNativeTransaction(
		func(tx *nativeTransaction) error {
			if err := tx.createDir(
				destination, 0700,
			); err != nil {
				return err
			}

			for _, artifact := range manifest.Artifacts {
				path := filepath.Join(
					destination,
					artifact.Filename,
				)

				if err := tx.createFile(
					path,
					result.Artifacts[artifact.Filename],
					0600,
				); err != nil {
					return err
				}

				data, err := readReleaseBuildArtifact(path)

				if err != nil {
					return err
				}

				if err := verifyReleaseArtifact(
					artifact, data,
				); err != nil {
					return err
				}
			}

			if err := tx.createFile(
				filepath.Join(destination, "manifest.json"),
				result.Manifest,
				0600,
			); err != nil {
				return err
			}

			if err := tx.createFile(
				filepath.Join(destination, "manifest.sig"),
				result.Signature,
				0600,
			); err != nil {
				return err
			}

			data, err := os.ReadFile(
				filepath.Join(destination, "manifest.json"),
			)

			if err != nil {
				return err
			}

			signature, err := os.ReadFile(
				filepath.Join(destination, "manifest.sig"),
			)

			if err != nil {
				return err
			}

			_, err = verifySignedReleaseManifest(
				data, signature, public,
			)

			return err
		},
	)
}
