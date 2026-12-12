package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func controlAcquireProcessLock(
	dir string,
) (func(), error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("absolute directory required")
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() ||
		info.Mode()&os.ModeSymlink != 0 ||
		info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe lock directory")
	}

	fd, err := syscall.Open(
		filepath.Join(dir, ".control.lock"),
		syscall.O_CREAT|
			syscall.O_RDWR|
			syscall.O_CLOEXEC|
			syscall.O_NOFOLLOW|
			syscall.O_NONBLOCK,
		0600,
	)
	if err != nil {
		return nil, err
	}

	var st syscall.Stat_t

	if err := syscall.Fstat(fd, &st); err != nil {
		syscall.Close(fd)
		return nil, err
	}

	if st.Mode&syscall.S_IFMT != syscall.S_IFREG ||
		st.Mode&0077 != 0 ||
		st.Nlink != 1 ||
		st.Uid != uint32(os.Geteuid()) {
		syscall.Close(fd)
		return nil, errors.New("unsafe lock file")
	}

	if err := syscall.Flock(
		fd, syscall.LOCK_EX|syscall.LOCK_NB,
	); err != nil {
		syscall.Close(fd)
		return nil, errors.New("control lock busy")
	}

	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = syscall.Close(fd)
	}, nil
}

func controlSyncDirectory(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()

	return f.Sync()
}
