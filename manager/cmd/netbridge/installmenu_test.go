package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflineDigest(t *testing.T) {
	for _, value := range []string{
		"",
		"invalid",
		strings.Repeat("a", 63),
		strings.Repeat("z", 64),
		strings.Repeat("a", 65),
	} {
		if validOfflineDigest(value) {
			t.Fatalf("invalid digest accepted: %q", value)
		}
	}

	if !validOfflineDigest(strings.Repeat("a", 64)) {
		t.Fatal("valid digest rejected")
	}
}

func TestOfflineCoreRead(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "core")

	if err := os.WriteFile(
		path, []byte("core fixture"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	data, err := readOfflineCore(path)

	if err != nil || string(data) != "core fixture" {
		t.Fatalf("core read failed: %v", err)
	}

	for _, invalid := range []string{
		root,
		"relative-core",
		filepath.Join(root, "missing"),
	} {
		if _, err := readOfflineCore(invalid); err == nil {
			t.Fatal("invalid core path accepted")
		}
	}
}

func TestOfflineMenuUnsupported(t *testing.T) {
	previous := nativeOfflineSupported

	defer func() {
		nativeOfflineSupported = previous
	}()

	nativeOfflineSupported = false

	var out bytes.Buffer

	offlineInstallationMenu(
		bufio.NewScanner(strings.NewReader("")),
		&out,
	)

	if !strings.Contains(
		out.String(), "requires Linux",
	) {
		t.Fatal("platform restriction missing")
	}
}

func TestOfflineMenuCancel(t *testing.T) {
	previous := nativeOfflineSupported
	previousInstall := nativeOfflineInstall

	defer func() {
		nativeOfflineSupported = previous
		nativeOfflineInstall = previousInstall
	}()

	nativeOfflineSupported = true
	called := false

	nativeOfflineInstall = func(
		nativeInstallRequest,
	) error {
		called = true
		return nil
	}

	var out bytes.Buffer

	offlineInstallationMenu(
		bufio.NewScanner(strings.NewReader("00\n")),
		&out,
	)

	if called {
		t.Fatal("cancelled installation executed")
	}
}

func TestOfflineRequestInvalidDigest(t *testing.T) {
	_, err := loadOfflineRequest(
		"iran", "", "", "", "invalid",
	)

	if err == nil {
		t.Fatal("invalid request accepted")
	}
}

func TestOfflineAdvancedNavigation(t *testing.T) {
	previous := nativeOfflineSupported

	defer func() {
		nativeOfflineSupported = previous
	}()

	nativeOfflineSupported = false

	var out bytes.Buffer

	integratedAdvanced(
		bufio.NewScanner(
			strings.NewReader("03\n00\n"),
		),
		&out,
	)

	if !strings.Contains(
		out.String(), "Offline Installation",
	) || !strings.Contains(
		out.String(), "requires Linux",
	) {
		t.Fatal("offline menu navigation failed")
	}
}
