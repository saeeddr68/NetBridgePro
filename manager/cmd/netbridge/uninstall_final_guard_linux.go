//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

type finalUninstallEntry struct {
	Device    uint64
	Inode     uint64
	Mode      uint32
	UID       uint32
	GID       uint32
	Links     uint64
	Size      int64
	Modified  int64
	Hash      string
	Directory bool
}

type finalUninstallEntries map[string]finalUninstallEntry

var finalPreviewSnapshot finalUninstallEntries
var finalActiveSnapshot finalUninstallEntries

func finalUninstallRead(
	path string,
) (finalUninstallEntry, error) {
	var entry finalUninstallEntry

	info, err := os.Lstat(path)
	if err != nil {
		return entry, err
	}

	if !info.IsDir() && !info.Mode().IsRegular() {
		return entry, fmt.Errorf(
			"unsupported filesystem object: %s", path,
		)
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return entry, fmt.Errorf("stat unavailable: %s", path)
	}

	if stat.Uid != 0 {
		return entry, fmt.Errorf("non-root ownership: %s", path)
	}

	if info.Mode().Perm()&0022 != 0 {
		return entry, fmt.Errorf("unsafe permissions: %s", path)
	}

	entry = finalUninstallEntry{
		Device:    uint64(stat.Dev),
		Inode:     uint64(stat.Ino),
		Mode:      uint32(info.Mode()),
		UID:       stat.Uid,
		GID:       stat.Gid,
		Links:     uint64(stat.Nlink),
		Size:      info.Size(),
		Modified:  info.ModTime().UnixNano(),
		Directory: info.IsDir(),
	}

	if !info.IsDir() {
		if stat.Nlink != 1 {
			return entry, fmt.Errorf("hardlink refused: %s", path)
		}

		entry.Hash, err = fileDigest(path)
		if err != nil {
			return entry, err
		}

		after, err := os.Lstat(path)
		if err != nil {
			return entry, err
		}

		if !os.SameFile(info, after) ||
			info.Size() != after.Size() ||
			!info.ModTime().Equal(after.ModTime()) {
			return entry, fmt.Errorf(
				"file changed while hashing: %s", path,
			)
		}
	}

	return entry, nil
}

func finalUninstallSnapshot(
	roots []string,
) (finalUninstallEntries, error) {
	result := make(finalUninstallEntries)

	for _, root := range roots {
		if !filepath.IsAbs(root) ||
			filepath.Clean(root) != root ||
			root == "/" {
			return nil, fmt.Errorf("invalid root: %s", root)
		}

		if err := universalSafeTree(root); err != nil {
			return nil, err
		}

		rootEntry, err := finalUninstallRead(root)
		if err != nil {
			return nil, err
		}

		err = filepath.WalkDir(
			root,
			func(
				path string,
				d os.DirEntry,
				err error,
			) error {
				if err != nil {
					return err
				}

				entry, err := finalUninstallRead(path)
				if err != nil {
					return err
				}

				if entry.Device != rootEntry.Device {
					return fmt.Errorf(
						"filesystem boundary refused: %s", path,
					)
				}

				if old, exists := result[path]; exists &&
					old != entry {
					return fmt.Errorf(
						"inconsistent inventory: %s", path,
					)
				}

				result[path] = entry
				return nil
			},
		)

		if err != nil {
			return nil, err
		}
	}

	return result, nil
}

func finalUninstallEqual(
	a, b finalUninstallEntries,
) bool {
	if len(a) != len(b) {
		return false
	}

	for path, entry := range a {
		other, ok := b[path]

		if !ok || other != entry {
			return false
		}
	}

	return true
}

func finalUninstallVerifyOne(
	path string,
	approved finalUninstallEntries,
) error {
	expected, ok := approved[path]
	if !ok {
		return fmt.Errorf(
			"path outside approved inventory: %s", path,
		)
	}

	actual, err := finalUninstallRead(path)
	if err != nil {
		return err
	}

	if expected.Directory {
		// Removing approved children changes directory
		// timestamps and link counts. Identity must remain.
		if !actual.Directory ||
			actual.Device != expected.Device ||
			actual.Inode != expected.Inode ||
			actual.Mode != expected.Mode ||
			actual.UID != expected.UID ||
			actual.GID != expected.GID {
			return fmt.Errorf("directory changed: %s", path)
		}

		return nil
	}

	if actual != expected {
		return fmt.Errorf("file changed: %s", path)
	}

	return nil
}

func finalUninstallRemoveOne(path string) error {
	if finalActiveSnapshot == nil {
		return fmt.Errorf("approved removal guard required")
	}

	if err := finalUninstallVerifyOne(
		path, finalActiveSnapshot,
	); err != nil {
		return err
	}

	// Never use RemoveAll here. A directory containing
	// an unexpected child must remain on disk.
	if err := os.Remove(path); err != nil {
		return err
	}

	delete(finalActiveSnapshot, path)

	return nil
}

func finalUninstallRemoveTree(path string) error {
	if finalActiveSnapshot == nil {
		return fmt.Errorf("approved removal guard required")
	}

	if err := universalSafeTree(path); err != nil {
		return err
	}

	var paths []string

	// Validate the entire subtree before deleting anything.
	err := filepath.WalkDir(
		path,
		func(
			name string,
			entry os.DirEntry,
			err error,
		) error {
			if err != nil {
				return err
			}

			if err := finalUninstallVerifyOne(
				name, finalActiveSnapshot,
			); err != nil {
				return err
			}

			paths = append(paths, name)
			return nil
		},
	)

	if err != nil {
		return err
	}

	// Children before parents.
	sort.Slice(paths, func(i, j int) bool {
		if len(paths[i]) != len(paths[j]) {
			return len(paths[i]) > len(paths[j])
		}

		return paths[i] > paths[j]
	})

	for _, name := range paths {
		if err := finalUninstallRemoveOne(name); err != nil {
			return err
		}
	}

	return nil
}

// Report known historical service accounts.
// Name matching alone never authorizes userdel/groupdel.
func finalReportLegacyAccounts(out io.Writer) {
	for _, name := range []string{
		"netbridge",
		"netbridge-mux",
	} {
		account, err := user.Lookup(name)
		if err != nil {
			continue
		}

		fmt.Fprintf(
			out,
			"[RETAINED ACCOUNT] %s UID=%s GID=%s\n",
			account.Username,
			account.Uid,
			account.Gid,
		)

		fmt.Fprintln(
			out,
			"Account ownership requires independent verification.",
		)
	}
}

func finalUninstallContains(
	root, path string,
) bool {
	return path == root ||
		strings.HasPrefix(path, root+"/")
}
