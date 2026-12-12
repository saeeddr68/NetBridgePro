package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

func workflowBackend(component, path, previous, candidate string) (releaseDurableBackend, error) {
	b := releaseApplyBackend{Replace: atomicReleaseReplaceLinux, Validate: func(p string) error {
		if p != path {
			return fmt.Errorf("unexpected binary path")
		}
		if err := managedTrustedFile(p, true); err != nil {
			return err
		}
		data, err := readReleaseBuildArtifact(p)
		if err != nil {
			return err
		}
		if err := validateReleaseELF(data, runtime.GOARCH); err != nil {
			return err
		}
		if component == "core" {
			_, err := runCommand(p, "validate-mvp", "--config", nativeConfigDir+"/config.json")
			return err
		}
		return nil
	}, Activate: func() error { return nil }, Health: func() error { return nil }}
	if component == "core" {
		b.Activate = func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, "/usr/bin/systemctl", "restart", "netbridge.service").Run()
		}
		var err error
		b, err = newLinuxCoreHealthBackend(b, previous, candidate)
		if err != nil {
			return releaseDurableBackend{}, err
		}
	} else if component == "manager" {
		b.Health = func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, path, "--version").Run()
		}
	} else {
		return releaseDurableBackend{}, fmt.Errorf("unknown component")
	}
	return newLinuxDurableReleaseBackend(b), nil
}

func workflowApply(s *bufio.Scanner, out io.Writer, path string, installed signedReleaseArtifact, candidate releaseUpdateCandidate, key ed25519.PublicKey) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root required")
	}
	b, err := workflowBackend(installed.Component, path, installed.SHA256, candidate.Artifact.SHA256)
	if err != nil {
		return err
	}
	if err = b.Apply.Validate(path); err != nil {
		return err
	}
	if err = b.Apply.Health(); err != nil {
		return err
	}
	confirmation, err := workflowPrompt(s, out, "Type APPLY to install (core restarts service): ")
	if err != nil {
		return err
	}
	if confirmation != "APPLY" {
		return fmt.Errorf("cancelled")
	}
	if err = nativeTrustedDirectory("/var/lib"); err != nil {
		return err
	}
	if err = os.Mkdir(filepath.Dir(workflowStore), 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err = nativeTrustedDirectory(filepath.Dir(workflowStore)); err != nil {
		return err
	}
	if err = os.Mkdir(workflowStore, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err = nativeTrustedDirectory(workflowStore); err != nil {
		return err
	}
	if err = guardPendingReleaseStages(workflowStore, ""); err != nil {
		return err
	}
	req := releaseStageRequest{Store: workflowStore, CurrentBinary: path, CurrentSHA256: installed.SHA256, ExpectedRelease: candidate.Release, Update: releaseUpdateRequest{Component: installed.Component, OS: "linux", Arch: runtime.GOARCH, CurrentVersion: installed.Version, Protocol: installed.Protocol, ConfigSchema: installed.ConfigSchema}}
	dir, err := stageVerifiedRelease(req, candidate, key)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Recovery stage:", dir)
	status, err := applyDurableRelease(req, dir, key, b)
	fmt.Fprintln(out, "Update status:", status)
	if status == "committed" && installed.Component == "manager" {
		fmt.Fprintln(out, "Exit and reopen Manager to use new version.")
	}
	return err
}

func workflowRecover(s *bufio.Scanner, out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root required")
	}
	component, err := workflowPrompt(s, out, "Component (core/manager): ")
	if err != nil {
		return err
	}
	path := "/usr/local/bin/netbridge-core"
	if component == "manager" {
		path = "/usr/local/bin/netbridge"
	} else if component != "core" {
		return fmt.Errorf("invalid component")
	}
	name, err := workflowPrompt(s, out, "Recovery stage name: ")
	if err != nil {
		return err
	}
	if filepath.Base(name) != name || name == "." || name == ".." {
		return fmt.Errorf("invalid stage")
	}
	dir := filepath.Join(workflowStore, name)
	if err = nativeTrustedDirectory(dir); err != nil {
		return err
	}
	if err = validateReleaseStore(dir); err != nil {
		return err
	}
	baseline, err := workflowPrompt(s, out, "Previous signed release directory: ")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	read, err := offlineReleaseReader(baseline)
	if err != nil {
		return err
	}
	key, err := trustedPublisherKey()
	if err != nil {
		return err
	}
	data, err := read(ctx, "manifest.json", releaseManifestLimit)
	if err != nil {
		return err
	}
	sig, err := read(ctx, "manifest.sig", 64)
	if err != nil {
		return err
	}
	m, err := verifySignedReleaseManifest(data, sig, key)
	if err != nil {
		return err
	}
	old, err := selectSignedReleaseArtifact(m, component, "linux", runtime.GOARCH)
	if err != nil {
		return err
	}
	data, err = readPrivateFile(filepath.Join(dir, "manifest.json"), releaseManifestLimit)
	if err != nil {
		return err
	}
	sig, err = readPrivateFile(filepath.Join(dir, "manifest.sig"), 64)
	if err != nil {
		return err
	}
	m, err = verifySignedReleaseManifest(data, sig, key)
	if err != nil {
		return err
	}
	next, err := selectSignedReleaseArtifact(m, component, "linux", runtime.GOARCH)
	if err != nil {
		return err
	}
	req := releaseStageRequest{Store: workflowStore, CurrentBinary: path, CurrentSHA256: old.SHA256, ExpectedRelease: m.Release, Update: releaseUpdateRequest{Component: component, OS: "linux", Arch: runtime.GOARCH, CurrentVersion: old.Version, Protocol: old.Protocol, ConfigSchema: old.ConfigSchema}}
	b, err := workflowBackend(component, path, old.SHA256, next.SHA256)
	if err != nil {
		return err
	}
	confirm, err := workflowPrompt(s, out, "Type RECOVER to recover interrupted update: ")
	if err != nil {
		return err
	}
	if confirm != "RECOVER" {
		return fmt.Errorf("cancelled")
	}
	status, err := recoverDurableRelease(req, dir, key, b)
	fmt.Fprintln(out, "Recovery status:", status)
	return err
}
