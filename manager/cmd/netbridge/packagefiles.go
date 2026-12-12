package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var roleFiles = []string{
	"config.json",
	"ca.crt",
	"node.crt",
	"node.key",
}

func checkPrivateDir(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("absolute path required")
	}

	info, err := os.Lstat(path)
	if err != nil {
		return err
	}

	if !info.IsDir() {
		return fmt.Errorf("invalid directory")
	}

	if runtime.GOOS == "linux" &&
		info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("private directory required")
	}

	return nil
}

func readPrivateFile(
	path string,
	limit int64,
) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("regular file required")
	}

	if info.Size() < 1 || info.Size() > limit {
		return nil, fmt.Errorf("invalid file size")
	}

	if runtime.GOOS == "linux" &&
		info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("unsafe file permissions")
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}

	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("file changed during open")
	}

	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}

	if len(data) == 0 || int64(len(data)) > limit {
		clear(data)
		return nil, fmt.Errorf("invalid file length")
	}

	return data, nil
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(
		path,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0600,
	)
	if err != nil {
		return err
	}

	success := false

	defer func() {
		f.Close()
		if !success {
			os.Remove(path)
		}
	}()

	n, err := f.Write(data)
	if err != nil {
		return err
	}

	if n != len(data) {
		return io.ErrShortWrite
	}

	if err := f.Sync(); err != nil {
		return err
	}

	if err := f.Close(); err != nil {
		return err
	}

	success = true
	return nil
}

func clearRoleFiles(p secureRolePackage) {
	for _, data := range p.Files {
		clear(data)
	}
}

func loadRoleDirectory(
	dir, role string,
) (secureRolePackage, error) {
	p := secureRolePackage{
		Version: 1,
		Role:    role,
		Files:   make(map[string][]byte),
	}

	if !validPackageRole(role) {
		return p, fmt.Errorf("invalid role")
	}

	if err := checkPrivateDir(dir); err != nil {
		return p, err
	}

	success := false

	defer func() {
		if !success {
			clearRoleFiles(p)
		}
	}()

	for _, name := range roleFiles {
		data, err := readPrivateFile(
			filepath.Join(dir, name),
			maxPackageFileSize,
		)

		if err != nil {
			return secureRolePackage{}, err
		}

		p.Files[name] = data
	}

	if err := p.validate(); err != nil {
		return secureRolePackage{}, err
	}

	success = true
	return p, nil
}

func separatedBundlePaths(packageDir, keyDir string) error {
	if !filepath.IsAbs(packageDir) || !filepath.IsAbs(keyDir) {
		return fmt.Errorf("absolute bundle paths required")
	}

	packageDir = filepath.Clean(packageDir)
	keyDir = filepath.Clean(keyDir)

	if runtime.GOOS == "windows" {
		packageDir = strings.ToLower(packageDir)
		keyDir = strings.ToLower(keyDir)
	}

	if packageDir == keyDir {
		return fmt.Errorf("package and key directories must differ")
	}

	for _, pair := range [][2]string{
		{packageDir, keyDir},
		{keyDir, packageDir},
	} {
		relative, err := filepath.Rel(pair[0], pair[1])

		if err == nil &&
			relative != ".." &&
			!strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("nested package and key directories forbidden")
		}
	}

	return nil
}

func exportRoleBundle(
	source, role, packageDir, keyDir string,
) (result error) {
	packageDir = filepath.Clean(packageDir)
	keyDir = filepath.Clean(keyDir)

	if err := separatedBundlePaths(packageDir, keyDir); err != nil {
		return err
	}

	for _, dir := range []string{packageDir, keyDir} {
		parent := filepath.Dir(dir)

		if err := checkPrivateDir(parent); err != nil {
			return err
		}

		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil {
			return err
		}

		if !sameBundlePath(resolved, parent) {
			return fmt.Errorf("symlinked output parent forbidden")
		}

		if _, err := os.Lstat(dir); err == nil {
			return fmt.Errorf("bundle destination already exists")
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	p, err := loadRoleDirectory(source, role)
	if err != nil {
		return err
	}
	defer clearRoleFiles(p)

	key, err := newPackageKey()
	if err != nil {
		return err
	}
	defer clear(key)

	encrypted, err := sealRolePackage(p, key)
	if err != nil {
		return err
	}

	packageCreated := false
	keyCreated := false
	packageWritten := false
	keyWritten := false
	success := false

	packagePath := filepath.Join(packageDir, role+".nbp")
	keyPath := filepath.Join(keyDir, role+".key")

	defer func() {
		if success {
			return
		}

		var cleanupErrors []error

		if packageWritten {
			cleanupErrors = append(cleanupErrors, os.Remove(packagePath))
		}
		if keyWritten {
			cleanupErrors = append(cleanupErrors, os.Remove(keyPath))
		}
		if packageCreated {
			cleanupErrors = append(cleanupErrors, os.Remove(packageDir))
		}
		if keyCreated {
			cleanupErrors = append(cleanupErrors, os.Remove(keyDir))
		}

		result = errors.Join(result, errors.Join(cleanupErrors...))
	}()

	if err := os.Mkdir(packageDir, 0700); err != nil {
		return err
	}
	packageCreated = true

	if err := os.Mkdir(keyDir, 0700); err != nil {
		return err
	}
	keyCreated = true

	if err := writePrivateFile(keyPath, key); err != nil {
		return err
	}
	keyWritten = true

	if err := writePrivateFile(packagePath, encrypted); err != nil {
		return err
	}
	packageWritten = true

	success = true
	return nil
}

func sameBundlePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)

	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}

	return a == b
}

func restoreRoleBundle(
	packagePath, keyPath, role, destination string,
) error {
	if err := checkPrivateDir(
		filepath.Dir(destination),
	); err != nil {
		return err
	}

	key, err := readPrivateFile(keyPath, 32)
	if err != nil {
		return err
	}
	defer clear(key)

	data, err := readPrivateFile(
		packagePath, maxPackageSize,
	)
	if err != nil {
		return err
	}

	p, err := openRolePackage(data, key, role)
	if err != nil {
		return err
	}
	defer clearRoleFiles(p)

	if err := os.Mkdir(destination, 0700); err != nil {
		return err
	}

	success := false

	defer func() {
		if !success {
			for _, name := range roleFiles {
				os.Remove(filepath.Join(destination, name))
			}
			os.Remove(destination)
		}
	}()

	for _, name := range roleFiles {
		if err := writePrivateFile(
			filepath.Join(destination, name),
			p.Files[name],
		); err != nil {
			return err
		}
	}

	success = true
	return nil
}
