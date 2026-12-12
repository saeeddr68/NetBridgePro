package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func syncReleaseDirectoryLinux(path string) error {
	if err := nativeTrustedDirectory(path); err != nil {
		return err
	}

	dir, err := os.Open(path)
	if err != nil {
		return err
	}

	return errors.Join(dir.Sync(), dir.Close())
}

func withReleaseRecoveryLockLinuxInner(
	store string,
	work func() error,
) error {
	if os.Geteuid() != 0 || work == nil {
		return fmt.Errorf("invalid recovery lock request")
	}

	if err := validateReleaseStore(store); err != nil {
		return err
	}

	if err := nativeTrustedDirectory(store); err != nil {
		return err
	}

	path := filepath.Join(store, ".recovery.lock")

	fd, err := syscall.Open(
		path,
		syscall.O_CREAT|syscall.O_RDWR|
			syscall.O_NOFOLLOW|syscall.O_CLOEXEC,
		0600,
	)
	if err != nil {
		return err
	}

	file := os.NewFile(uintptr(fd), path)
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	if !ok || stat.Uid != 0 || stat.Nlink != 1 ||
		!info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 {
		return fmt.Errorf("untrusted recovery lock")
	}

	if err := syscall.Flock(
		fd, syscall.LOCK_EX|syscall.LOCK_NB,
	); err != nil {
		return fmt.Errorf("recovery lock unavailable: %w", err)
	}

	defer syscall.Flock(fd, syscall.LOCK_UN)

	current, err := os.Lstat(path)
	if err != nil {
		return err
	}

	if !os.SameFile(info, current) {
		return fmt.Errorf("recovery lock identity changed")
	}

	return work()
}

func writeReleaseJournalLinux(
	directory string,
	j releaseJournal,
	initial bool,
) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root privileges required")
	}

	if err := validateReleaseStore(directory); err != nil {
		return err
	}

	if err := nativeTrustedDirectory(directory); err != nil {
		return err
	}

	data, err := encodeReleaseJournal(j)
	if err != nil {
		return err
	}

	path := filepath.Join(directory, "journal.json")

	if initial {
		if j.Phase != "prepared" {
			return fmt.Errorf("invalid initial phase")
		}

		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("journal already exists")
		} else if !os.IsNotExist(err) {
			return err
		}
	} else {
		oldData, err := readPrivateFile(path, 16384)
		if err != nil {
			return err
		}

		old, err := decodeReleaseJournal(oldData)
		if err != nil {
			return err
		}

		expected, err := advanceReleaseJournal(old, j.Phase)
		if err != nil || expected != j {
			return fmt.Errorf("journal transition conflict")
		}
	}

	file, err := os.CreateTemp(directory, ".journal-*")
	if err != nil {
		return err
	}

	temporary := file.Name()
	defer os.Remove(temporary)
	defer file.Close()

	if err := file.Chmod(0600); err != nil {
		return err
	}

	n, err := file.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return fmt.Errorf("short journal write")
	}

	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}

	if initial {
		if err := os.Link(temporary, path); err != nil {
			return err
		}
		if err := os.Remove(temporary); err != nil {
			return err
		}
	} else {
		if err := os.Rename(temporary, path); err != nil {
			return err
		}
	}

	if err := syncReleaseDirectoryLinux(directory); err != nil {
		return err
	}

	actual, err := readPrivateFile(path, 16384)
	if err != nil {
		return err
	}

	restored, err := decodeReleaseJournal(actual)
	if err != nil || restored != j {
		return fmt.Errorf("journal verification failed")
	}

	return nil
}

func withReleaseRecoveryLockLinux(
	store string,
	work func() error,
) error {
	return controlOperationExternal(func() error {
		return withReleaseRecoveryLockLinuxInner(store, work)
	})
}
