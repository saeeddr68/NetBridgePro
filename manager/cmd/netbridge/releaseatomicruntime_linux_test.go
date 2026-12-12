package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseRealAtomicReplacement(t *testing.T) {
	if os.Getenv("NETBRIDGE_UPDATE_TEST") != "YES" {
		t.Skip("isolated Linux update test not enabled")
	}

	if os.Geteuid() != 0 {
		t.Fatal("isolated test requires root")
	}

	parent := os.Getenv("NETBRIDGE_UPDATE_LAB")

	if !filepath.IsAbs(parent) ||
		filepath.Dir(parent) != "/var/lib" ||
		!bytes.HasPrefix(
			[]byte(filepath.Base(parent)),
			[]byte("netbridge-v1-install."),
		) {
		t.Fatal("invalid isolated lab directory")
	}

	if err := nativeTrustedDirectory(parent); err != nil {
		t.Fatal(err)
	}

	lab, err := os.MkdirTemp(parent, "update-runtime-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(lab)

	original, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}

	candidate, err := os.ReadFile("/usr/bin/false")
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(original, candidate) {
		t.Fatal("test executables are identical")
	}

	path := filepath.Join(lab, "test-binary")

	if err := os.WriteFile(path, original, 0755); err != nil {
		t.Fatal(err)
	}

	originalInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := atomicReleaseReplaceLinux(
		path, releaseDataDigest(original), candidate,
	); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, candidate) {
		t.Fatal("candidate replacement mismatch", err)
	}

	newInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if os.SameFile(originalInfo, newInfo) {
		t.Fatal("binary was not replaced with a new inode")
	}

	if newInfo.Mode().Perm() != 0755 {
		t.Fatal("incorrect executable permissions")
	}

	t.Log("Real atomic rename: PASS")
	t.Log("Candidate SHA256: PASS")
	t.Log("New inode: PASS")

	if err := atomicReleaseReplaceLinux(
		path, releaseDataDigest(original), original,
	); err == nil {
		t.Fatal("stale digest accepted")
	}

	t.Log("Stale digest protection: PASS")

	if err := atomicReleaseReplaceLinux(
		path, releaseDataDigest(candidate), original,
	); err != nil {
		t.Fatal(err)
	}

	restored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(restored, original) {
		t.Fatal("rollback binary mismatch", err)
	}

	t.Log("Real atomic rollback: PASS")

	link := filepath.Join(lab, "symbolic-binary")

	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}

	if err := atomicReleaseReplaceLinux(
		link, releaseDataDigest(original), candidate,
	); err == nil {
		t.Fatal("symbolic executable accepted")
	}

	t.Log("Symbolic executable rejection: PASS")

	files, err := os.ReadDir(lab)
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range files {
		if file.Name() != "test-binary" &&
			file.Name() != "symbolic-binary" {
			t.Fatal("unexpected temporary artifact", file.Name())
		}
	}

	t.Log("Temporary file cleanup: PASS")
}
