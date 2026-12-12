//go:build linux

package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQuickRealWorkflow(t *testing.T) {
	if os.Getenv("NETBRIDGE_QUICK_TEST") != "YES" {
		t.Skip("explicit laboratory execution required")
	}

	if os.Geteuid() != 0 {
		t.Fatal("root required")
	}

	const lab = "/var/lib/netbridge-v1-install.MsvdrDVU"

	const digest = "5d44ace2c0050762f883e3baefe074d32a94d27249862e706c0e42f45e399cea"

	corePath := filepath.Join(
		lab, "bin", "netbridge-core-linux-amd64",
	)

	core, err := readOfflineCore(corePath)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(core)

	if err := validateCoreDigest(core, digest); err != nil {
		t.Fatal(err)
	}

	if err := nativeTrustedDirectory(lab); err != nil {
		t.Fatal(err)
	}

	work, err := os.MkdirTemp(lab, "quick-test.")
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := os.RemoveAll(work); err != nil {
			t.Errorf("workspace cleanup failed: %v", err)
		} else {
			t.Log("Private test workspace removed: PASS")
		}
	}()

	t.Log("Trusted real Core: PASS")

	var output bytes.Buffer
	var iranCA [32]byte
	var iranCert [32]byte
	iranCalls := 0

	request := deploymentRequest{
		ServerIP:   "127.0.0.1",
		TunnelPort: 37070,
		PublicPort: 38443,
		TargetPort: 39090,
		Output:     filepath.Join(work, "pair"),
	}

	err = quickIranWorkflow(
		core, digest, request, work, runCommand,
		func(r nativeInstallRequest) error {
			iranCalls++

			if r.Role != "iran" ||
				r.Package.Role != "iran" {
				return fmt.Errorf("incorrect Iran role")
			}

			if err := validateCoreDigest(
				r.Core, r.SHA256,
			); err != nil {
				return err
			}

			if err := validateRoleCertificates(
				r.Package, time.Now(),
			); err != nil {
				return err
			}

			iranCA = sha256.Sum256(
				r.Package.Files["ca.crt"],
			)

			iranCert = sha256.Sum256(
				r.Package.Files["node.crt"],
			)

			return nil
		},
		&output,
	)

	if err != nil {
		t.Fatal(err)
	}

	if iranCalls != 1 {
		t.Fatal("unexpected Iran installation callback count")
	}

	t.Log("Real Iran generation workflow: PASS")

	for _, path := range []string{
		request.Output,
		filepath.Join(work, "verified-core"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("temporary plaintext or executable retained")
		}
	}

	t.Log("Temporary credential cleanup: PASS")

	packagePath := filepath.Join(
		work, "connection", "foreign.nbp",
	)

	keyPath := filepath.Join(
		work, "security-key", "foreign.key",
	)

	for _, path := range []string{
		packagePath, keyPath,
	} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}

		if !info.Mode().IsRegular() ||
			info.Mode().Perm() != 0600 {
			t.Fatal("unsafe exported file permissions")
		}
	}

	t.Log("Encrypted foreign export: PASS")

	oldPlatform := quickPlatformCheck
	oldInstall := nativeOfflineInstall
	oldFinalize := quickFinalize
	defer func() { quickFinalize = oldFinalize }()

	quickFinalize = func(out io.Writer) {
		fmt.Fprintln(out, "Installation completed successfully.")
	}

	defer func() {
		quickPlatformCheck = oldPlatform
		nativeOfflineInstall = oldInstall
	}()

	quickPlatformCheck = func() error {
		return nil
	}

	foreignCalls := 0

	nativeOfflineInstall = func(
		r nativeInstallRequest,
	) error {
		foreignCalls++

		if r.Role != "foreign" ||
			r.Package.Role != "foreign" {
			return fmt.Errorf("incorrect foreign role")
		}

		if err := validateCoreDigest(
			r.Core, r.SHA256,
		); err != nil {
			return err
		}

		if err := validateRoleCertificates(
			r.Package, time.Now(),
		); err != nil {
			return err
		}

		if sha256.Sum256(
			r.Package.Files["ca.crt"],
		) != iranCA {
			return fmt.Errorf("CA mismatch")
		}

		if sha256.Sum256(
			r.Package.Files["node.crt"],
		) == iranCert {
			return fmt.Errorf("node certificates reused")
		}

		return nil
	}

	input := strings.Join([]string{
		packagePath,
		keyPath,
		corePath,
		digest,
		"INSTALL",
		"",
	}, "\n")

	output.Reset()

	quickInstallMenu(
		bufio.NewScanner(strings.NewReader(input)),
		&output, "foreign",
	)

	if foreignCalls != 1 {
		t.Fatal("foreign installation callback not reached")
	}

	if !strings.Contains(
		output.String(),
		"Installation completed successfully.",
	) {
		t.Fatal("foreign workflow did not complete")
	}

	t.Log("Foreign menu workflow: PASS")
	t.Log("Shared CA and independent certificates: PASS")

	input = strings.Join([]string{
		packagePath,
		keyPath,
		corePath,
		digest,
		"CANCEL",
		"",
	}, "\n")

	output.Reset()

	quickInstallMenu(
		bufio.NewScanner(strings.NewReader(input)),
		&output, "foreign",
	)

	if foreignCalls != 1 {
		t.Fatal("cancelled installation reached callback")
	}

	t.Log("Installation cancellation: PASS")

	encrypted, err := readPrivateFile(
		packagePath, maxPackageSize,
	)
	if err != nil {
		t.Fatal(err)
	}

	encrypted[len(encrypted)-1] ^= 1

	tamperedPath := filepath.Join(
		filepath.Dir(packagePath), "tampered.nbp",
	)

	if err := writePrivateFile(
		tamperedPath, encrypted,
	); err != nil {
		t.Fatal(err)
	}

	input = strings.Join([]string{
		tamperedPath,
		keyPath,
		corePath,
		digest,
		"INSTALL",
		"",
	}, "\n")

	output.Reset()

	quickInstallMenu(
		bufio.NewScanner(strings.NewReader(input)),
		&output, "foreign",
	)

	if foreignCalls != 1 {
		t.Fatal("tampered package reached callback")
	}

	if !strings.Contains(
		output.String(), "Validation failed:",
	) {
		t.Fatal("tampered package rejection not reported")
	}

	t.Log("Tampered package rejection: PASS")
	t.Log("Actual systemd installation callbacks: MOCKED")
	t.Log("QUICK WORKFLOW RUNTIME: PASS")
}
