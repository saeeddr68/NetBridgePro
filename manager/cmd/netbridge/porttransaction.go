package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type portConfigTransaction struct {
	Path           string
	ExpectedSHA256 string
	Candidate      []byte
}

type portConfigReceipt struct {
	BackupPath      string
	PreviousSHA256  string
	CandidateSHA256 string
	Applied         bool
	Restored        bool
}

type portConfigValidator func(string) error

type portConfigActivator func() error

func portConfigDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func validatePortConfigTransaction(
	r portConfigTransaction,
) error {
	if !filepath.IsAbs(r.Path) ||
		filepath.Clean(r.Path) != r.Path {
		return fmt.Errorf("invalid configuration path")
	}

	if filepath.Base(r.Path) != "config.json" {
		return fmt.Errorf("unexpected configuration filename")
	}

	digest, err := hex.DecodeString(r.ExpectedSHA256)

	if err != nil || len(digest) != sha256.Size {
		return fmt.Errorf("invalid expected SHA256")
	}

	if len(r.Candidate) == 0 ||
		len(r.Candidate) > managedMaxConfigSize {
		return fmt.Errorf("invalid candidate size")
	}

	if _, err := parseManagedPorts(r.Candidate); err != nil {
		return fmt.Errorf("invalid candidate: %w", err)
	}

	return nil
}

func createPortConfigFile(
	dir, pattern string,
	data []byte,
) (string, error) {
	if err := checkPrivateDir(dir); err != nil {
		return "", err
	}

	f, err := os.CreateTemp(dir, pattern)

	if err != nil {
		return "", err
	}

	name := f.Name()
	complete := false

	defer func() {
		if !complete {
			f.Close()
			os.Remove(name)
		}
	}()

	if err := f.Chmod(0600); err != nil {
		return "", err
	}

	n, err := f.Write(data)

	if err != nil {
		return "", err
	}

	if n != len(data) {
		return "", fmt.Errorf("incomplete configuration write")
	}

	if err := f.Sync(); err != nil {
		return "", err
	}

	if err := f.Close(); err != nil {
		return "", err
	}

	complete = true
	return name, nil
}

func verifyPortConfigDigest(
	path, expected string,
) error {
	data, err := readPrivateFile(
		path, managedMaxConfigSize,
	)

	if err != nil {
		return err
	}

	defer clear(data)

	if portConfigDigest(data) != expected {
		return fmt.Errorf("configuration SHA256 mismatch")
	}

	return nil
}

func applyPortConfigTransaction(
	request portConfigTransaction,
	validate portConfigValidator,
	activate portConfigActivator,
	replace func(string, string) error,
) (portConfigReceipt, error) {
	var receipt portConfigReceipt

	if validate == nil ||
		activate == nil ||
		replace == nil {
		return receipt, fmt.Errorf(
			"transaction callbacks are required",
		)
	}

	if err := validatePortConfigTransaction(
		request,
	); err != nil {
		return receipt, err
	}

	dir := filepath.Dir(request.Path)

	if err := checkPrivateDir(dir); err != nil {
		return receipt, err
	}

	if err := nativeSafeParent(request.Path); err != nil {
		return receipt, err
	}

	original, err := readPrivateFile(
		request.Path, managedMaxConfigSize,
	)

	if err != nil {
		return receipt, err
	}

	defer clear(original)

	receipt.PreviousSHA256 = portConfigDigest(original)
	receipt.CandidateSHA256 = portConfigDigest(request.Candidate)

	expected, _ := hex.DecodeString(request.ExpectedSHA256)
	actual := sha256.Sum256(original)

	if !bytes.Equal(expected, actual[:]) {
		return receipt, fmt.Errorf(
			"configuration changed since preparation",
		)
	}

	oldInventory, err := parseManagedPorts(original)

	if err != nil {
		return receipt, err
	}

	newInventory, err := parseManagedPorts(request.Candidate)

	if err != nil {
		return receipt, err
	}

	if oldInventory.Role != newInventory.Role ||
		oldInventory.TunnelPort != newInventory.TunnelPort {
		return receipt, fmt.Errorf(
			"role or tunnel port modification rejected",
		)
	}

	if bytes.Equal(original, request.Candidate) {
		return receipt, fmt.Errorf("configuration unchanged")
	}

	if err := validate(request.Path); err != nil {
		return receipt, fmt.Errorf(
			"original configuration validation: %w", err,
		)
	}

	candidate, err := createPortConfigFile(
		dir, ".port-candidate-*", request.Candidate,
	)

	if err != nil {
		return receipt, err
	}

	defer os.Remove(candidate)

	if err := validate(candidate); err != nil {
		return receipt, fmt.Errorf(
			"candidate validation: %w", err,
		)
	}

	if err := verifyPortConfigDigest(
		candidate, receipt.CandidateSHA256,
	); err != nil {
		return receipt, err
	}

	backup, err := createPortConfigFile(
		dir, ".port-backup-*", original,
	)

	if err != nil {
		return receipt, err
	}

	receipt.BackupPath = backup

	if err := verifyPortConfigDigest(
		backup, receipt.PreviousSHA256,
	); err != nil {
		return receipt, err
	}

	if err := verifyPortConfigDigest(
		request.Path, receipt.PreviousSHA256,
	); err != nil {
		return receipt, err
	}

	if err := replace(candidate, request.Path); err != nil {
		return receipt, fmt.Errorf(
			"configuration replacement: %w", err,
		)
	}

	receipt.Applied = true

	rollback := func(cause error) error {
		if err := verifyPortConfigDigest(
			backup, receipt.PreviousSHA256,
		); err != nil {
			return errors.Join(cause, err)
		}

		if err := verifyPortConfigDigest(
			request.Path, receipt.CandidateSHA256,
		); err != nil {
			return errors.Join(
				cause,
				fmt.Errorf("rollback conflict: %w", err),
			)
		}

		restore, err := createPortConfigFile(
			dir, ".port-restore-*", original,
		)

		if err != nil {
			return errors.Join(cause, err)
		}

		defer os.Remove(restore)

		if err := replace(
			restore, request.Path,
		); err != nil {
			return errors.Join(cause, err)
		}

		if err := verifyPortConfigDigest(
			request.Path, receipt.PreviousSHA256,
		); err != nil {
			return errors.Join(cause, err)
		}

		receipt.Restored = true
		receipt.Applied = false

		if err := activate(); err != nil {
			return errors.Join(
				cause,
				fmt.Errorf(
					"configuration restored; service recovery failed: %w",
					err,
				),
			)
		}

		return cause
	}

	if err := verifyPortConfigDigest(
		request.Path, receipt.CandidateSHA256,
	); err != nil {
		failure := rollback(err)
		return receipt, failure
	}

	if err := activate(); err != nil {
		failure := rollback(
			fmt.Errorf("activation failed: %w", err),
		)
		return receipt, failure
	}

	return receipt, nil
}
