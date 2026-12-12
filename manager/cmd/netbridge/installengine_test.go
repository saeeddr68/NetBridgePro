package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeInstallLayout(t *testing.T) {
	root := t.TempDir()

	layout := nativeInstallLayout{
		ConfigDir: filepath.Join(root, "config"),
		CorePath:  filepath.Join(root, "core"),
		UnitPath:  filepath.Join(root, "service"),
		LockPath:  filepath.Join(root, "lock"),
	}

	if err := layout.validate(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		layout.CorePath, []byte("existing"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := layout.validate(); err == nil {
		t.Fatal("existing core accepted")
	}

	data, err := os.ReadFile(layout.CorePath)

	if err != nil || string(data) != "existing" {
		t.Fatal("existing core modified")
	}
}

func TestNativeInstallLayoutDuplicate(t *testing.T) {
	root := t.TempDir()

	layout := nativeInstallLayout{
		ConfigDir: filepath.Join(root, "config"),
		CorePath:  filepath.Join(root, "core"),
		UnitPath:  filepath.Join(root, "core"),
		LockPath:  filepath.Join(root, "lock"),
	}

	if err := layout.validate(); err == nil {
		t.Fatal("duplicate path accepted")
	}
}

func TestNativeInstallRejectInvalidDigest(t *testing.T) {
	root := t.TempDir()

	layout := nativeInstallLayout{
		ConfigDir: filepath.Join(root, "config"),
		CorePath:  filepath.Join(root, "core"),
		UnitPath:  filepath.Join(root, "service"),
		LockPath:  filepath.Join(root, "lock"),
	}

	request := nativeInstallRequest{
		Role:   "iran",
		Core:   []byte("untrusted core"),
		SHA256: "invalid",
		Package: secureRolePackage{
			Role: "iran",
		},
	}

	called := false

	err := installNativeFiles(
		request,
		layout,
		func(string, string) error {
			called = true
			return nil
		},
		func(*nativeTransaction) error {
			called = true
			return nil
		},
	)

	if err == nil || called {
		t.Fatal("invalid core reached installation")
	}

	entries, err := os.ReadDir(root)

	if err != nil || len(entries) != 0 {
		t.Fatal("invalid core created files")
	}
}

func TestNativeInstallRejectWrongRole(t *testing.T) {
	request := nativeInstallRequest{
		Role: "iran",
		Package: secureRolePackage{
			Role: "foreign",
		},
	}

	called := false

	err := installNativeFiles(
		request,
		nativeInstallLayout{},
		func(string, string) error {
			called = true
			return nil
		},
		func(*nativeTransaction) error {
			called = true
			return nil
		},
	)

	if err == nil || called {
		t.Fatal("wrong role reached installation")
	}
}
