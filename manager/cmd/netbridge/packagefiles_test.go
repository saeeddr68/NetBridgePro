package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func makeRoleDirectory(t *testing.T, parent string) string {
	t.Helper()

	dir := filepath.Join(parent, "source")

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}

	for _, name := range roleFiles {
		if err := writePrivateFile(
			filepath.Join(dir, name),
			[]byte("test-"+name),
		); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func TestPrivateFileNoOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")

	if err := writePrivateFile(
		path, []byte("original"),
	); err != nil {
		t.Fatal(err)
	}

	if err := writePrivateFile(
		path, []byte("replacement"),
	); err == nil {
		t.Fatal("overwrite accepted")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != "original" {
		t.Fatal("original file changed")
	}
}

func TestRoleBundleStorage(t *testing.T) {
	root := t.TempDir()
	source := makeRoleDirectory(t, root)
	iran := filepath.Join(root, "iran")
	foreign := filepath.Join(root, "foreign")
	iranKeys := filepath.Join(root, "iran-keys")
	foreignKeys := filepath.Join(root, "foreign-keys")

	if err := exportRoleBundle(
		source, "iran", iran, iranKeys,
	); err != nil {
		t.Fatal(err)
	}

	if err := exportRoleBundle(
		source, "foreign", foreign, foreignKeys,
	); err != nil {
		t.Fatal(err)
	}

	iranKey, err := os.ReadFile(
		filepath.Join(iranKeys, "iran.key"),
	)
	if err != nil {
		t.Fatal(err)
	}

	foreignKey, err := os.ReadFile(
		filepath.Join(foreignKeys, "foreign.key"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(iranKey, foreignKey) {
		t.Fatal("role keys are identical")
	}

	restored := filepath.Join(root, "restored")

	if err := restoreRoleBundle(
		filepath.Join(iran, "iran.nbp"),
		filepath.Join(iranKeys, "iran.key"),
		"iran",
		restored,
	); err != nil {
		t.Fatal(err)
	}

	for _, name := range roleFiles {
		original, err := os.ReadFile(
			filepath.Join(source, name),
		)
		if err != nil {
			t.Fatal(err)
		}

		recovered, err := os.ReadFile(
			filepath.Join(restored, name),
		)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(original, recovered) {
			t.Fatal("restored file mismatch:", name)
		}
	}

	if err := exportRoleBundle(
		source, "iran", iran, iranKeys,
	); err == nil {
		t.Fatal("existing bundle overwritten")
	}

	if err := restoreRoleBundle(
		filepath.Join(iran, "iran.nbp"),
		filepath.Join(iranKeys, "iran.key"),
		"iran",
		restored,
	); err == nil {
		t.Fatal("existing deployment overwritten")
	}

	for _, tc := range []struct {
		key  string
		role string
	}{
		{filepath.Join(foreignKeys, "foreign.key"), "iran"},
		{filepath.Join(iranKeys, "iran.key"), "foreign"},
	} {
		rejected := filepath.Join(root, "rejected")

		if err := restoreRoleBundle(
			filepath.Join(iran, "iran.nbp"),
			tc.key,
			tc.role,
			rejected,
		); err == nil {
			t.Fatal("invalid restore accepted")
		}

		if _, err := os.Stat(rejected); !os.IsNotExist(err) {
			t.Fatal("rejected output directory created")
		}
	}
}

func TestPrivateFileSizeLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversized")

	if err := writePrivateFile(
		path, make([]byte, 33),
	); err != nil {
		t.Fatal(err)
	}

	if _, err := readPrivateFile(path, 32); err == nil {
		t.Fatal("oversized key accepted")
	}
}

func TestPrivatePermissions(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux permission test")
	}

	root := t.TempDir()
	path := filepath.Join(root, "key")

	if err := writePrivateFile(
		path, []byte("test"),
	); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0600 {
		t.Fatal("incorrect file permissions")
	}

	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := readPrivateFile(path, 32); err == nil {
		t.Fatal("insecure file accepted")
	}
}

func TestPrivateFileSymlink(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux symlink test")
	}

	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")

	if err := writePrivateFile(
		target, []byte("secret"),
	); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if _, err := readPrivateFile(link, 32); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestSeparatedBundlePaths(t *testing.T) {
	root := t.TempDir()

	source := makeRoleDirectory(t, root)
	packages := filepath.Join(root, "packages")
	keys := filepath.Join(root, "keys")

	for _, pair := range [][2]string{
		{packages, packages},
		{packages, filepath.Join(packages, "keys")},
		{filepath.Join(keys, "packages"), keys},
		{"relative", keys},
	} {
		if err := exportRoleBundle(
			source, "iran", pair[0], pair[1],
		); err == nil {
			t.Fatal("unsafe bundle layout accepted")
		}
	}

	if err := exportRoleBundle(
		source, "iran", packages, keys,
	); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		filepath.Join(packages, "iran.key"),
		filepath.Join(keys, "iran.nbp"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("package and key separation failed")
		}
	}

	for _, dir := range []string{packages, keys} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatal("unexpected output files")
		}

		if runtime.GOOS == "linux" {
			info, err := os.Stat(dir)
			if err != nil || info.Mode().Perm() != 0700 {
				t.Fatal("unsafe directory permissions")
			}
		}
	}

	if err := restoreRoleBundle(
		filepath.Join(packages, "iran.nbp"),
		filepath.Join(keys, "iran.key"),
		"iran",
		filepath.Join(root, "restored-separated"),
	); err != nil {
		t.Fatal(err)
	}
}

func TestSeparatedBundleConflict(t *testing.T) {
	root := t.TempDir()
	source := makeRoleDirectory(t, root)
	packages := filepath.Join(root, "packages")
	keys := filepath.Join(root, "keys")

	if err := os.Mkdir(keys, 0700); err != nil {
		t.Fatal(err)
	}

	sentinel := filepath.Join(keys, "existing.key")

	if err := writePrivateFile(
		sentinel, []byte("original"),
	); err != nil {
		t.Fatal(err)
	}

	if err := exportRoleBundle(
		source, "iran", packages, keys,
	); err == nil {
		t.Fatal("existing key directory accepted")
	}

	if _, err := os.Lstat(packages); !os.IsNotExist(err) {
		t.Fatal("partial package directory left behind")
	}

	data, err := os.ReadFile(sentinel)

	if err != nil || string(data) != "original" {
		t.Fatal("existing key changed")
	}
}
