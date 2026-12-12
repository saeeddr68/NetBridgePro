package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxOfflineCoreSize = 64 * 1024 * 1024

var nativeOfflineSupported = false

var nativeOfflineInstall = func(
	request nativeInstallRequest,
) error {
	return fmt.Errorf("installation requires Linux")
}

func readOfflineCore(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("absolute core path required")
	}

	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() <= 0 ||
		info.Size() > maxOfflineCoreSize {
		return nil, fmt.Errorf("invalid core file")
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("core file changed")
	}

	data, err := io.ReadAll(
		io.LimitReader(file, maxOfflineCoreSize+1),
	)

	if err != nil {
		return nil, err
	}

	if len(data) == 0 ||
		len(data) > maxOfflineCoreSize {
		return nil, fmt.Errorf("invalid core size")
	}

	return data, nil
}

func validOfflineDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32
}

func loadOfflineRequest(
	role, packagePath, keyPath,
	corePath, digest string,
) (nativeInstallRequest, error) {
	var request nativeInstallRequest

	if _, err := runtimeRole(role); err != nil {
		return request, err
	}

	if !validOfflineDigest(digest) {
		return request, fmt.Errorf("invalid SHA256")
	}

	if !filepath.IsAbs(packagePath) ||
		!filepath.IsAbs(keyPath) {
		return request, fmt.Errorf("absolute package paths required")
	}

	packageDir := filepath.Dir(packagePath)
	keyDir := filepath.Dir(keyPath)

	if err := separatedBundlePaths(
		packageDir, keyDir,
	); err != nil {
		return request, err
	}

	for _, dir := range []string{
		packageDir, keyDir,
	} {
		if err := checkPrivateDir(dir); err != nil {
			return request, err
		}
	}

	key, err := readPrivateFile(keyPath, 32)
	if err != nil {
		return request, err
	}

	defer clear(key)

	encrypted, err := readPrivateFile(
		packagePath, maxPackageSize,
	)
	if err != nil {
		return request, err
	}

	bundle, err := openRolePackage(
		encrypted, key, role,
	)
	if err != nil {
		return request, err
	}

	success := false

	defer func() {
		if !success {
			clearRoleFiles(bundle)
		}
	}()

	if err := validateRoleCertificates(
		bundle, time.Now(),
	); err != nil {
		return request, err
	}

	core, err := readOfflineCore(corePath)
	if err != nil {
		return request, err
	}

	if err := validateCoreDigest(
		core, digest,
	); err != nil {
		return request, err
	}

	request = nativeInstallRequest{
		Role:    role,
		Core:    core,
		SHA256:  digest,
		Package: bundle,
	}

	success = true

	return request, nil
}

func offlineInstallationMenu(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	fmt.Fprintln(out, "\nOFFLINE INSTALLATION")

	if !nativeOfflineSupported {
		fmt.Fprintln(out, "Installation requires Linux.")
		return
	}

	fmt.Fprintln(out, "01. Install as Server")
	fmt.Fprintln(out, "02. Install as Client")
	fmt.Fprintln(out, "00. Back")

	choice, ok := promptValue(
		scanner, out, "Select role",
	)
	if !ok {
		return
	}

	var role string

	switch normalize(choice) {
	case "1", "01":
		role = "iran"
	case "2", "02":
		role = "foreign"
	default:
		return
	}

	values := make([]string, 0, 4)

	for _, label := range []string{
		"Connection package path",
		"Separate connection key path",
		"Trusted Core binary path",
		"Expected Core SHA256",
	} {
		value, ok := promptValue(
			scanner, out, label,
		)
		if !ok {
			return
		}

		values = append(
			values, strings.TrimSpace(value),
		)
	}

	fmt.Fprintln(out, "Checking installation files...")

	request, err := loadOfflineRequest(
		role,
		values[0],
		values[1],
		values[2],
		values[3],
	)

	if err != nil {
		fmt.Fprintln(out, "Validation failed:", err)
		return
	}

	defer clearRoleFiles(request.Package)

	fmt.Fprintln(out, "Core integrity: OK")
	fmt.Fprintln(out, "Connection certificates: OK")
	fmt.Fprintln(out, "Role:", role)
	fmt.Fprintln(out, "Service: netbridge.service")
	fmt.Fprintln(out, "Existing files will not be overwritten.")
	fmt.Fprintln(out, "Use only a trusted Core and trusted digest.")
	fmt.Fprintln(out, "Experimental installer: laboratory use only.")

	confirm, ok := promptValue(
		scanner, out, "Type INSTALL to continue",
	)

	if !ok || confirm != "INSTALL" {
		fmt.Fprintln(out, "Installation cancelled.")
		return
	}

	fmt.Fprintln(out, "Installing NetBridge...")

	if err := nativeOfflineInstall(request); err != nil {
		fmt.Fprintln(out, "Installation failed:", err)
		fmt.Fprintln(out, "Review the error before retrying.")
		return
	}

	fmt.Fprintln(out, "Installation completed successfully.")
	fmt.Fprintln(out, "Service process health: OK")
	fmt.Fprintln(out, "Tunnel connectivity: not yet verified")
	fmt.Fprintln(out, "Automatic boot start: not enabled")
}
