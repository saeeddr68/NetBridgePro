package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestQuickPortDefaults(t *testing.T) {
	var out bytes.Buffer

	port, ok := quickPort(
		bufio.NewScanner(strings.NewReader("\n")),
		&out, "Port", 7070,
	)

	if !ok || port != 7070 {
		t.Fatal("default port failed")
	}
}

func TestQuickPortInvalid(t *testing.T) {
	for _, input := range []string{
		"0\n", "65536\n", "-1\n", "abc\n", "",
	} {
		var out bytes.Buffer

		if _, ok := quickPort(
			bufio.NewScanner(strings.NewReader(input)),
			&out, "Port", 7070,
		); ok {
			t.Fatalf("invalid port accepted: %q", input)
		}
	}
}

func TestQuickPortUnicode(t *testing.T) {
	var out bytes.Buffer

	port, ok := quickPort(
		bufio.NewScanner(strings.NewReader(
			"\u06f8\u06f4\u06f4\u06f3\n",
		)),
		&out, "Port", 7070,
	)

	if !ok || port != 8443 {
		t.Fatal("Unicode port normalization failed")
	}
}

func TestQuickConfirm(t *testing.T) {
	for _, input := range []string{
		"", "\n", "n\n", "maybe\n",
	} {
		var out bytes.Buffer

		if quickConfirm(
			bufio.NewScanner(strings.NewReader(input)),
			&out,
		) {
			t.Fatal("unsafe confirmation accepted")
		}
	}

	var out bytes.Buffer

	if !quickConfirm(
		bufio.NewScanner(strings.NewReader("INSTALL\n")),
		&out,
	) {
		t.Fatal("valid confirmation rejected")
	}
}

func TestQuickPlatformRestriction(t *testing.T) {
	old := quickPlatformCheck
	defer func() { quickPlatformCheck = old }()

	quickPlatformCheck = func() error {
		return fmt.Errorf("installation requires Linux")
	}

	for _, role := range []string{"iran", "foreign"} {
		var out bytes.Buffer

		quickInstallMenu(
			bufio.NewScanner(strings.NewReader("")),
			&out, role,
		)

		if !strings.Contains(
			out.String(), "requires Linux",
		) {
			t.Fatal("platform restriction missing")
		}
	}
}

func TestQuickIranRejectDigest(t *testing.T) {
	called := false

	err := quickIranWorkflow(
		[]byte("fixture"),
		strings.Repeat("0", 64),
		deploymentRequest{},
		t.TempDir(),
		func(string, ...string) (string, error) {
			called = true
			return "", nil
		},
		func(nativeInstallRequest) error {
			called = true
			return nil
		},
		&bytes.Buffer{},
	)

	if err == nil || called {
		t.Fatal("unverified core reached execution")
	}
}

func TestQuickIranRejectPorts(t *testing.T) {
	core := []byte("fixture")
	digest := fmt.Sprintf("%x", sha256.Sum256(core))
	called := false

	err := quickIranWorkflow(
		core, digest,
		deploymentRequest{
			ServerIP:   "127.0.0.1",
			TunnelPort: 7070,
			PublicPort: 7070,
			TargetPort: 8443,
		},
		t.TempDir(),
		func(string, ...string) (string, error) {
			called = true
			return "", nil
		},
		func(nativeInstallRequest) error {
			called = true
			return nil
		},
		&bytes.Buffer{},
	)

	if err == nil || called {
		t.Fatal("invalid deployment reached execution")
	}
}
