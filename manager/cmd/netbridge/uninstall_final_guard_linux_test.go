//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func finalTestRoot(t *testing.T) string {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("root required for ownership policy")
	}

	root, err := os.MkdirTemp("/root", "nbp-uninstall-test-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		finalActiveSnapshot = nil
		os.RemoveAll(root)
	})

	return root
}

func finalTestWrite(
	t *testing.T,
	path, content string,
) {
	t.Helper()

	if err := os.WriteFile(
		path, []byte(content), 0600,
	); err != nil {
		t.Fatal(err)
	}
}

func finalTestApprove(t *testing.T, root string) {
	t.Helper()

	snapshot, err := finalUninstallSnapshot(
		[]string{root},
	)

	if err != nil {
		t.Fatal(err)
	}

	finalActiveSnapshot = snapshot
}

func TestFinalUninstallApprovedTree(t *testing.T) {
	root := finalTestRoot(t)
	tree := filepath.Join(root, "approved")

	if err := os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}

	finalTestWrite(t, filepath.Join(tree, "a"), "A")
	finalTestWrite(t, filepath.Join(tree, "b"), "B")

	finalTestApprove(t, tree)

	if err := finalUninstallRemoveTree(tree); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(tree); !os.IsNotExist(err) {
		t.Fatal("approved tree remains")
	}
}

func TestFinalUninstallOutsideInventory(t *testing.T) {
	root := finalTestRoot(t)

	a := filepath.Join(root, "approved")
	b := filepath.Join(root, "protected")

	finalTestWrite(t, a, "A")
	finalTestWrite(t, b, "B")

	finalTestApprove(t, a)

	if err := finalUninstallRemoveOne(b); err == nil {
		t.Fatal("outside path accepted")
	}

	if _, err := os.Stat(b); err != nil {
		t.Fatal("protected file changed")
	}
}

func TestFinalUninstallNewChild(t *testing.T) {
	root := finalTestRoot(t)
	a := filepath.Join(root, "approved")
	b := filepath.Join(root, "unexpected")

	finalTestWrite(t, a, "A")
	finalTestApprove(t, root)
	finalTestWrite(t, b, "B")

	if err := finalUninstallRemoveTree(root); err == nil {
		t.Fatal("new child accepted")
	}

	for _, path := range []string{a, b} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("file unexpectedly removed:", path)
		}
	}
}

func TestFinalUninstallModifiedFile(t *testing.T) {
	root := finalTestRoot(t)
	path := filepath.Join(root, "approved")

	finalTestWrite(t, path, "before")
	finalTestApprove(t, root)
	finalTestWrite(t, path, "after")

	if err := finalUninstallRemoveTree(root); err == nil {
		t.Fatal("modified file accepted")
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "after" {
		t.Fatal("modified file not preserved")
	}
}

func TestFinalUninstallSymlink(t *testing.T) {
	root := finalTestRoot(t)
	path := filepath.Join(root, "link")

	if err := os.Symlink("/etc/passwd", path); err != nil {
		t.Fatal(err)
	}

	if _, err := finalUninstallSnapshot(
		[]string{root},
	); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestFinalUninstallHardlink(t *testing.T) {
	root := finalTestRoot(t)
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")

	finalTestWrite(t, a, "A")

	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}

	if _, err := finalUninstallSnapshot(
		[]string{root},
	); err == nil {
		t.Fatal("hardlink accepted")
	}
}

func TestFinalUninstallNoApproval(t *testing.T) {
	root := finalTestRoot(t)
	path := filepath.Join(root, "protected")

	finalTestWrite(t, path, "protected")
	finalActiveSnapshot = nil

	if err := finalUninstallRemoveOne(path); err == nil {
		t.Fatal("unapproved removal accepted")
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatal("protected file removed")
	}
}

func TestFinalUninstallSnapshotMismatch(t *testing.T) {
	root := finalTestRoot(t)
	path := filepath.Join(root, "file")

	finalTestWrite(t, path, "one")

	before, err := finalUninstallSnapshot(
		[]string{root},
	)

	if err != nil {
		t.Fatal(err)
	}

	finalTestWrite(t, path, "two")

	after, err := finalUninstallSnapshot(
		[]string{root},
	)

	if err != nil {
		t.Fatal(err)
	}

	if finalUninstallEqual(before, after) {
		t.Fatal("modified snapshot accepted")
	}
}
