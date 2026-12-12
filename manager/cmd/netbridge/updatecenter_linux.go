package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
)

func printInstalledReleaseBinary(
	out io.Writer,
	component string,
	path string,
) error {
	fmt.Fprintf(out, "\n%s\nPath: %s\n", component, path)

	_, err := os.Lstat(path)

	if os.IsNotExist(err) {
		fmt.Fprintln(out, "Status: Not installed")
		return nil
	}
	if err != nil {
		return err
	}

	if err := managedTrustedFile(path, true); err != nil {
		return err
	}

	data, err := readReleaseBuildArtifact(path)
	if err != nil {
		return err
	}

	if err := validateReleaseELF(data, runtime.GOARCH); err != nil {
		return err
	}

	fmt.Fprintln(out, "Status: Binary present")
	fmt.Fprintf(out, "Size: %d bytes\n", len(data))
	fmt.Fprintf(out, "SHA256: %s\n", releaseDataDigest(data))
	fmt.Fprintf(out, "Architecture: %s\n", runtime.GOARCH)
	fmt.Fprintln(out, "Installed version: Not verified")
	fmt.Fprintln(out, "Publisher signature: Not verified")
	return nil
}

func printNativeInstalledVersions(out io.Writer) error {
	fmt.Fprintln(out, "\n========== INSTALLED VERSIONS ==========")

	coreErr := printInstalledReleaseBinary(
		out, "NetBridge Core", "/usr/local/bin/netbridge-core",
	)

	managerErr := printInstalledReleaseBinary(
		out, "NetBridge Manager", "/usr/local/bin/netbridge",
	)

	fmt.Fprintln(out, "Running process identity is not verified.")

	return errors.Join(coreErr, managerErr)
}

func init() {
	nativeUpdateCenterBackend.Versions = printNativeInstalledVersions
	nativeUpdateCenterBackend.Prepare = workflowPrepare
	nativeUpdateCenterBackend.Rollback = workflowRecover
}
