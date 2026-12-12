package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var quickPlatformCheck = func() error {
	return fmt.Errorf("installation requires Linux")
}

var quickWorkspace = func() (string, error) {
	return "", fmt.Errorf("Linux workspace required")
}

func quickDefault(
	scanner *bufio.Scanner,
	out io.Writer,
	label, fallback string,
) (string, bool) {
	fmt.Fprintf(out, "%s [%s]: ", label, fallback)

	if !scanner.Scan() {
		return "", false
	}

	value := strings.TrimSpace(scanner.Text())

	if value == "" {
		value = fallback
	}

	return value, true
}

func quickPort(
	scanner *bufio.Scanner,
	out io.Writer,
	label string,
	fallback int,
) (int, bool) {
	value, ok := quickDefault(
		scanner, out, label, strconv.Itoa(fallback),
	)

	if !ok {
		return 0, false
	}

	port, err := strconv.Atoi(normalize(value))

	if err != nil || port < 1 || port > 65535 {
		fmt.Fprintln(out, "Invalid port.")
		return 0, false
	}

	return port, true
}

func quickReadCore(
	scanner *bufio.Scanner,
	out io.Writer,
) ([]byte, string, bool) {
	data, digest, err := currentEmbeddedCore()
	if err != nil {
		fmt.Fprintln(out, "Embedded Core verification failed:", err)
		return nil, "", false
	}

	fmt.Fprintln(out, "Core source: Embedded")
	fmt.Fprintln(out, "Core SHA256:", digest)
	fmt.Fprintln(out, "Core integrity: PASS")
	return data, digest, true
}

func quickConfirm(
	scanner *bufio.Scanner,
	out io.Writer,
) bool {
	fmt.Fprintln(out, "Existing installations will not be overwritten.")
	fmt.Fprintln(out, "Experimental installer: laboratory use only.")
	fmt.Fprint(out, "Confirm installation [y/N]: ")

	if !scanner.Scan() ||
		!quickAccepted(scanner.Text()) {
		fmt.Fprintln(out, "Installation cancelled.")
		return false
	}

	return true
}

func quickInstallMenu(
	scanner *bufio.Scanner,
	out io.Writer,
	role string,
) {
	if _, err := runtimeRole(role); err != nil {
		fmt.Fprintln(out, err)
		return
	}

	if err := quickPlatformCheck(); err != nil {
		fmt.Fprintln(out, err)
		return
	}

	if role == "iran" {
		quickInstallIran(scanner, out)
	} else {
		rc3Foreign(scanner, out)
	}
}

func quickInstallIran(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	uiHeading(out, "SMART INSTALLATION / SERVER")

	tunnelName, ok := promptTunnelName(scanner, out)
	if !ok {
		return
	}

	core, _, ok := quickReadCore(scanner, out)
	if !ok {
		return
	}
	defer clear(core)

	ip, ok := quickDefault(scanner, out, "Server IP", detectedIranIP())
	if !ok {
		return
	}

	tunnel, ok := quickPort(
		scanner, out, "Tunnel port", 7070,
	)
	if !ok {
		return
	}

	ports, ok := promptMultiPorts(scanner, out, tunnel, 8443)
	if !ok {
		return
	}

	public := ports[0]
	target := public

	if net.ParseIP(ip) == nil {
		fmt.Fprintln(out, "Invalid Iran IP.")
		return
	}

	if err := checkInstallMultiPorts(tunnel, ports); err != nil {
		fmt.Fprintln(out, "Port check failed:", err)
		fmt.Fprintln(out, "Choose different ports and try again.")
		return
	}

	fmt.Fprintln(out, "TCP port availability: OK")

	uiHeading(out, "INSTALLATION SUMMARY")
	fmt.Fprintln(out, "Role:", formatTunnelRole("server", tunnelName))
	fmt.Fprintln(out, "Server IP:", ip)
	fmt.Fprintln(out, "Tunnel port:", tunnel)
	fmt.Fprintln(out, "Public ports:", formatMultiPorts(ports))
	fmt.Fprintln(out, "Client target ports:", formatMultiPorts(ports))

	if !quickConfirm(scanner, out) {
		return
	}

	if err := checkInstallMultiPorts(tunnel, ports); err != nil {
		fmt.Fprintln(out, "Port availability changed:", err)
		return
	}

	work, err := quickWorkspace()

	if err != nil {
		fmt.Fprintln(out, "Workspace failed:", err)
		return
	}

	fmt.Fprintln(out, "Preparing secure enrollment...")

	if err := backgroundPairing(deploymentRequest{ClientPorts: ports, TunnelName: tunnelName, ServerIP: ip, TunnelPort: tunnel, PublicPort: public, TargetPort: target, Output: filepath.Join(work, "pair")}, work, out); err != nil {
		fmt.Fprintln(out, "[FAIL] Enrollment failed:", err)
		return
	}
	uiContinue(scanner, out)
}

func quickIranWorkflow(
	core []byte,
	digest string,
	deployment deploymentRequest,
	work string,
	run commandRunner,
	install func(nativeInstallRequest) error,
	out io.Writer,
) (result error) {
	if err := validateCoreDigest(core, digest); err != nil {
		return err
	}

	if err := deployment.validate(); err != nil {
		return err
	}

	if err := checkPrivateDir(work); err != nil {
		return err
	}

	if deployment.Output != filepath.Join(work, "pair") {
		return fmt.Errorf("invalid generation workspace")
	}

	if run == nil || install == nil {
		return fmt.Errorf("installation callbacks required")
	}

	executable := filepath.Join(work, "verified-core")

	if err := writePrivateFile(executable, core); err != nil {
		return err
	}

	defer func() {
		if err := os.Remove(executable); err != nil {
			fmt.Fprintln(out, "Temporary Core cleanup:", err)
		}
	}()

	if err := os.Chmod(executable, 0700); err != nil {
		return err
	}

	fmt.Fprintln(out, "[1/4] Generating secure connection...")

	// Remove temporary plaintext credentials on return.
	defer func() {
		if err := os.RemoveAll(deployment.Output); err != nil {
			fmt.Fprintln(out, "Credential cleanup requires inspection:", err)
		}
	}()

	if err := generatePair(executable, deployment, run); err != nil {
		return err
	}

	iranDir := filepath.Join(deployment.Output, "iran")
	foreignDir := filepath.Join(deployment.Output, "foreign")

	iran, err := loadRoleDirectory(iranDir, "iran")
	if err != nil {
		return err
	}
	defer clearRoleFiles(iran)

	foreign, err := loadRoleDirectory(foreignDir, "foreign")
	if err != nil {
		return err
	}
	defer clearRoleFiles(foreign)

	now := time.Now()

	if err := validateRoleCertificates(iran, now); err != nil {
		return err
	}

	if err := validateRoleCertificates(foreign, now); err != nil {
		return err
	}

	fmt.Fprintln(out, "[2/4] Exporting foreign connection...")

	packages := filepath.Join(work, "connection")
	keys := filepath.Join(work, "security-key")

	if err := exportRoleBundle(
		foreignDir, "foreign", packages, keys,
	); err != nil {
		return err
	}

	packagePath := filepath.Join(packages, "foreign.nbp")
	keyPath := filepath.Join(keys, "foreign.key")

	fmt.Fprintln(out, "Connection file:", packagePath)
	fmt.Fprintln(out, "Separate security key:", keyPath)
	fmt.Fprintln(out, "Transfer the two files separately.")

	// Verify that the exported package can be opened.
	key, err := readPrivateFile(keyPath, 32)
	if err != nil {
		return err
	}
	defer clear(key)

	encrypted, err := readPrivateFile(
		packagePath, maxPackageSize,
	)
	if err != nil {
		return err
	}

	restored, err := openRolePackage(
		encrypted, key, "foreign",
	)
	if err != nil {
		return err
	}
	defer clearRoleFiles(restored)

	if err := validateRoleCertificates(restored, now); err != nil {
		return err
	}

	for _, name := range roleFiles {
		if string(restored.Files[name]) != string(foreign.Files[name]) {
			return fmt.Errorf("export verification failed: %s", name)
		}
	}

	fmt.Fprintln(out, "[3/4] Installing Iran service...")

	request := nativeInstallRequest{
		Role:    "iran",
		Core:    core,
		SHA256:  digest,
		Package: iran,
	}

	if err := install(request); err != nil {
		return err
	}

	fmt.Fprintln(out, "[4/4] Iran service installed.")
	fmt.Fprintln(out, "Next: Install as Client.")

	return nil
}

func quickInstallForeign(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	fmt.Fprintln(out, "\n=== INSTALL CLIENT ===")

	packagePath, ok := promptValue(
		scanner, out, "Connection file path: ",
	)
	if !ok {
		return
	}

	keyPath, ok := promptValue(
		scanner, out, "Separate security key path: ",
	)
	if !ok {
		return
	}

	corePath := nativeCorePath
	digest := rc2CoreDigest(runtime.GOARCH)
	if digest == "" || checkReusableCore(corePath, digest) != nil {
		var ok bool
		corePath, ok = quickDefault(scanner, out, "Trusted Core binary", nativeCorePath)
		if !ok {
			return
		}
		digest, ok = promptValue(scanner, out, "Trusted Core SHA256: ")
		if !ok {
			return
		}
	}

	fmt.Fprintln(out, "[1/3] Validating connection...")

	request, err := loadOfflineRequest(
		"foreign", packagePath, keyPath, corePath, digest,
	)

	if err != nil {
		fmt.Fprintln(out, "Validation failed:", err)
		return
	}

	defer clearRoleFiles(request.Package)
	defer clear(request.Core)

	fmt.Fprintln(out, "Connection certificates: OK")
	fmt.Fprintln(out, "Core integrity: OK")

	if !quickConfirm(scanner, out) {
		return
	}

	fmt.Fprintln(out, "[2/3] Installing Foreign service...")

	if err := nativeOfflineInstall(request); err != nil {
		fmt.Fprintln(out, "Installation failed:", err)
		return
	}

	fmt.Fprintln(out, "[3/3] Foreign service installed.")
	quickSuccess(out)
}

func quickSuccess(out io.Writer) {
	quickFinalize(out)
	fmt.Fprintln(out, "Tunnel connectivity: not yet verified")
}
