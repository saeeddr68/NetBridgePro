//go:build linux

package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallRuntimeOwnership(t *testing.T) {
	info, err := os.Lstat("/")
	if err != nil {
		t.Fatal(err)
	}
	if !uninstallRuntimeOwned(info) {
		t.Fatal("root directory rejected")
	}
}

func TestUninstallRuntimeAbsent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent")
	if err := uninstallRuntimeDir(
		io.Discard, path, "core.sock", false,
	); err != nil {
		t.Fatal(err)
	}
}

func TestUninstallRuntimeRejectSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")

	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	if err := uninstallRuntimeDir(
		io.Discard, link, "core.sock", false,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(link); err != nil {
		t.Fatal("symlink unexpectedly removed")
	}
}

func runtimeTestDirectory(t *testing.T) string {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("root required")
	}

	dir, err := os.MkdirTemp("/run", "nbp-runtime-test-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		os.RemoveAll(dir)
	})

	return dir
}

func TestUninstallRuntimeActiveSocket(t *testing.T) {
	dir := runtimeTestDirectory(t)
	path := filepath.Join(dir, "core.sock")

	listener, err := net.ListenUnix(
		"unix",
		&net.UnixAddr{Name: path, Net: "unix"},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}

	if err := uninstallRuntimeDir(
		io.Discard, dir, "core.sock", true,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(path); err != nil {
		t.Fatal("active socket was removed")
	}
}

func TestUninstallRuntimeStaleSocket(t *testing.T) {
	dir := runtimeTestDirectory(t)
	path := filepath.Join(dir, "core.sock")

	listener, err := net.ListenUnix(
		"unix",
		&net.UnixAddr{Name: path, Net: "unix"},
	)
	if err != nil {
		t.Fatal(err)
	}

	listener.SetUnlinkOnClose(false)

	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		t.Fatal(err)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	if err := uninstallRuntimeDir(
		io.Discard, dir, "core.sock", true,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("stale runtime was not removed")
	}
}

func TestUninstallRuntimePreserveLock(t *testing.T) {
	for _, name := range []string{
		".control.lock",
		"core.sock.lock",
	} {
		t.Run(name, func(t *testing.T) {
			dir := runtimeTestDirectory(t)
			path := filepath.Join(dir, "core.sock")
			lock := filepath.Join(dir, name)

			if err := os.WriteFile(lock, nil, 0600); err != nil {
				t.Fatal(err)
			}

			before, err := os.Lstat(lock)
			if err != nil {
				t.Fatal(err)
			}

			listener, err := net.ListenUnix(
				"unix",
				&net.UnixAddr{Name: path, Net: "unix"},
			)
			if err != nil {
				t.Fatal(err)
			}

			listener.SetUnlinkOnClose(false)

			if err := os.Chmod(path, 0600); err != nil {
				listener.Close()
				t.Fatal(err)
			}

			if err := listener.Close(); err != nil {
				t.Fatal(err)
			}

			if err := uninstallRuntimeDir(
				io.Discard, dir, "core.sock", true,
			); err != nil {
				t.Fatal(err)
			}

			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatal("stale socket retained")
			}

			after, err := os.Lstat(lock)
			if err != nil {
				t.Fatal("stable lock removed")
			}

			if !os.SameFile(before, after) {
				t.Fatal("stable lock inode changed")
			}
		})
	}
}

func TestUninstallRuntimeUnknownEntry(t *testing.T) {
	dir := runtimeTestDirectory(t)
	path := filepath.Join(dir, "unknown.txt")

	if err := os.WriteFile(path, []byte("protected"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := uninstallRuntimeDir(
		io.Discard, dir, "core.sock", true,
	); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "protected" {
		t.Fatal("unknown file modified or removed")
	}
}
