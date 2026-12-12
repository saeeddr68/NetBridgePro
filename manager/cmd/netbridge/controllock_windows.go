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
		info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe lock directory")
	}

	path, err := syscall.UTF16PtrFromString(
		filepath.Join(dir, ".control.lock"),
	)
	if err != nil {
		return nil, err
	}

	handle, err := syscall.CreateFile(
		path,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, nil, syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL|0x00200000,
		0,
	)
	if err != nil {
		return nil, errors.New("control lock unavailable")
	}

	var details syscall.ByHandleFileInformation

	if err := syscall.GetFileInformationByHandle(
		handle, &details,
	); err != nil {
		syscall.CloseHandle(handle)
		return nil, err
	}

	if details.FileAttributes&0x400 != 0 ||
		details.FileAttributes&0x10 != 0 ||
		details.NumberOfLinks != 1 {
		syscall.CloseHandle(handle)
		return nil, errors.New("unsafe lock file")
	}

	return func() {
		_ = syscall.CloseHandle(handle)
	}, nil
}

// Windows development platform only.
// Directory durability is not guaranteed here.
func controlSyncDirectory(string) error {
	return nil
}
