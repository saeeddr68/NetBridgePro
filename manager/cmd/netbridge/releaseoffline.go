package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func validReleaseAssetName(name string) bool {
	switch name {
	case "manifest.json",
		"manifest.sig",
		"netbridge-core-linux-amd64",
		"netbridge-core-linux-arm64",
		"netbridge-linux-amd64",
		"netbridge-linux-arm64":
		return true
	}

	return false
}

func readBoundedReleaseAsset(
	reader io.Reader,
	limit int64,
) ([]byte, error) {
	if limit < 1 || limit > releaseArtifactLimit {
		return nil, fmt.Errorf("invalid asset limit")
	}

	data, err := io.ReadAll(
		io.LimitReader(reader, limit+1),
	)

	if err != nil {
		return nil, err
	}

	if len(data) == 0 ||
		int64(len(data)) > limit {
		return nil, fmt.Errorf("invalid asset size")
	}

	return data, nil
}

func offlineReleaseReader(
	directory string,
) (releaseAssetReader, error) {
	if !filepath.IsAbs(directory) ||
		filepath.Clean(directory) != directory {
		return nil, fmt.Errorf("invalid release directory")
	}

	info, err := os.Lstat(directory)

	if err != nil {
		return nil, err
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("release directory required")
	}

	resolved, err := filepath.EvalSymlinks(directory)

	if err != nil {
		return nil, err
	}

	if !sameBundlePath(resolved, directory) {
		return nil, fmt.Errorf("symbolic release directory rejected")
	}

	return func(
		ctx context.Context,
		name string,
		limit int64,
	) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if !validReleaseAssetName(name) {
			return nil, fmt.Errorf("invalid asset filename")
		}

		if limit < 1 || limit > releaseArtifactLimit {
			return nil, fmt.Errorf("invalid asset limit")
		}

		current, err := os.Lstat(directory)

		if err != nil {
			return nil, err
		}

		if !os.SameFile(info, current) {
			return nil, fmt.Errorf("release directory changed")
		}

		path := filepath.Join(directory, name)

		if err := nativeSafeParent(path); err != nil {
			return nil, err
		}

		before, err := os.Lstat(path)

		if err != nil {
			return nil, err
		}

		if !before.Mode().IsRegular() ||
			before.Size() < 1 ||
			before.Size() > limit {
			return nil, fmt.Errorf("invalid offline asset")
		}

		file, err := os.Open(path)

		if err != nil {
			return nil, err
		}

		defer file.Close()

		opened, err := file.Stat()

		if err != nil {
			return nil, err
		}

		if !os.SameFile(before, opened) {
			return nil, fmt.Errorf("offline asset changed")
		}

		data, err := readBoundedReleaseAsset(
			file, limit,
		)

		if err != nil {
			return nil, err
		}

		if int64(len(data)) != before.Size() {
			return nil, fmt.Errorf("offline asset size changed")
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		return data, nil
	}, nil
}
