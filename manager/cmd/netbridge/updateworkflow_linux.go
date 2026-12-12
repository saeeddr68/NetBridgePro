package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"
)

const workflowStore = "/var/lib/netbridge/versions"

func workflowPrompt(s *bufio.Scanner, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	if !s.Scan() {
		return "", fmt.Errorf("input cancelled")
	}
	v := strings.TrimSpace(s.Text())
	if v == "" {
		return "", fmt.Errorf("empty input")
	}
	return v, nil
}

func workflowInstalled(ctx context.Context, component, path, baseline string) (signedReleaseArtifact, error) {
	var empty signedReleaseArtifact
	if err := managedTrustedFile(path, true); err != nil {
		return empty, err
	}
	read, err := offlineReleaseReader(baseline)
	if err != nil {
		return empty, err
	}
	key, err := trustedPublisherKey()
	if err != nil {
		return empty, err
	}
	data, err := read(ctx, "manifest.json", releaseManifestLimit)
	if err != nil {
		return empty, err
	}
	sig, err := read(ctx, "manifest.sig", 64)
	if err != nil {
		return empty, err
	}
	manifest, err := verifySignedReleaseManifest(data, sig, key)
	if err != nil {
		return empty, err
	}
	artifact, err := selectSignedReleaseArtifact(manifest, component, "linux", runtime.GOARCH)
	if err != nil {
		return empty, err
	}
	installed, err := readReleaseBuildArtifact(path)
	if err != nil {
		return empty, err
	}
	if int64(len(installed)) != artifact.Size || releaseDataDigest(installed) != artifact.SHA256 {
		return empty, fmt.Errorf("installed binary does not match signed baseline")
	}
	return artifact, nil
}

// Acquire and verify a signed release before explicit installation.
func workflowPrepare(action updateCenterAction, s *bufio.Scanner, out io.Writer) error {
	component, path := "core", "/usr/local/bin/netbridge-core"
	if action == updateManagerOnline || action == updateManagerOffline {
		component, path = "manager", "/usr/local/bin/netbridge"
	}
	baseline, err := workflowPrompt(s, out, "Installed signed release directory: ")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	installed, err := workflowInstalled(ctx, component, path, baseline)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Verified installed version: %s\n", installed.Version)
	var read releaseAssetReader
	if action == updateCoreOnline || action == updateManagerOnline {
		owner, e := workflowPrompt(s, out, "GitHub owner: ")
		if e != nil {
			return e
		}
		repo, e := workflowPrompt(s, out, "GitHub repository: ")
		if e != nil {
			return e
		}
		tag, e := workflowPrompt(s, out, "Release tag: ")
		if e != nil {
			return e
		}
		read, err = onlineReleaseReader(owner, repo, tag)
	} else {
		dir, e := workflowPrompt(s, out, "New signed release directory: ")
		if e != nil {
			return e
		}
		read, err = offlineReleaseReader(dir)
	}
	if err != nil {
		return err
	}
	key, err := trustedPublisherKey()
	if err != nil {
		return err
	}
	candidate, err := acquireReleaseUpdate(ctx, releaseUpdateRequest{Component: component, OS: "linux", Arch: runtime.GOARCH, CurrentVersion: installed.Version, Protocol: installed.Protocol, ConfigSchema: installed.ConfigSchema}, key, read)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Verified update: %s -> %s\nSHA256: %s\nSignature and compatibility: PASS\n", installed.Version, candidate.Artifact.Version, candidate.Artifact.SHA256)
	return workflowApply(s, out, path, installed, candidate, key)
}
