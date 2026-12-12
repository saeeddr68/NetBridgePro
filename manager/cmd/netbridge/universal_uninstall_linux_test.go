package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUniversalKnownCopiesPolicy(t *testing.T) {
	for path, hash := range universalKnownCopies() {
		if !filepath.IsAbs(path) ||
			!strings.HasPrefix(path, "/root/netbridge-") {
			t.Fatalf("unexpected path: %s", path)
		}

		if strings.Contains(path, "backup") ||
			strings.Contains(path, "recovery") {
			t.Fatalf("recovery file targeted: %s", path)
		}

		if len(hash) != 64 {
			t.Fatalf("invalid digest: %s", path)
		}
	}
}

func TestUniversalRejectSymlink(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root required")
	}

	dir, err := os.MkdirTemp("/root", "nbp-safe-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "unsafe")

	if err := os.Symlink("/etc/passwd", path); err != nil {
		t.Fatal(err)
	}

	if err := universalSafeTree(path); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestUniversalRejectHardlink(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root required")
	}

	dir, err := os.MkdirTemp("/root", "nbp-link-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")

	if err := os.WriteFile(a, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}

	if err := universalSafeTree(a); err == nil {
		t.Fatal("hardlink accepted")
	}
}
