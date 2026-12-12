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
)

type deploymentRequest struct {
	ClientPorts []int
	TunnelName  string
	ServerIP    string
	TunnelPort  int
	PublicPort  int
	TargetPort  int
	Output      string
}

func (r deploymentRequest) validate() error {
	if r.ClientPorts != nil {
		if err := validateMultiPorts(
			r.ClientPorts, r.TunnelPort,
		); err != nil {
			return err
		}

		if r.PublicPort != r.ClientPorts[0] ||
			r.TargetPort != r.ClientPorts[0] {
			return fmt.Errorf(
				"primary port does not match client port list",
			)
		}
	}
	if r.TunnelName != "" {
		if err := validateTunnelName(r.TunnelName); err != nil {
			return err
		}
	}
	ip := net.ParseIP(r.ServerIP)

	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("invalid server IP")
	}

	for _, p := range []int{
		r.TunnelPort, r.PublicPort, r.TargetPort,
	} {
		if p < 1 || p > 65535 {
			return fmt.Errorf("invalid port")
		}
	}

	if r.TunnelPort == r.PublicPort {
		return fmt.Errorf("tunnel and public ports conflict")
	}

	if !filepath.IsAbs(r.Output) {
		return fmt.Errorf("absolute output path required")
	}

	if _, err := os.Lstat(r.Output); err == nil {
		return fmt.Errorf("output already exists")
	} else if !os.IsNotExist(err) {
		return err
	}

	return nil
}

func generatePair(
	core string,
	r deploymentRequest,
	run commandRunner,
) error {
	if err := r.validate(); err != nil {
		return err
	}

	if !filepath.IsAbs(core) {
		return fmt.Errorf("absolute core path required")
	}

	output, err := run(
		core, "init",
		"--mode", "mux",
		"--server-ip", r.ServerIP,
		"--tunnel-port", strconv.Itoa(r.TunnelPort),
		"--listen-port", strconv.Itoa(r.PublicPort),
		"--target-port", strconv.Itoa(r.TargetPort),
		"--output", r.Output,
	)

	if err != nil {
		return fmt.Errorf("generation failed: %w: %s", err, output)
	}

	for _, role := range []string{"iran", "foreign"} {
		dir := filepath.Join(r.Output, role)

		for _, name := range []string{
			"config.json", "ca.crt", "node.crt", "node.key",
		} {
			path := filepath.Join(dir, name)

			info, err := os.Lstat(path)

			if err != nil {
				return err
			}

			if !info.Mode().IsRegular() || info.Size() == 0 {
				return fmt.Errorf("invalid deployment file: %s", name)
			}

			if runtime.GOOS == "linux" &&
				info.Mode().Perm()&0077 != 0 {
				return fmt.Errorf("unsafe permissions: %s", name)
			}
		}

		if len(r.ClientPorts) > 1 {
			configPath := filepath.Join(dir, "config.json")

			data, err := readPrivateFile(
				configPath, 1024*1024,
			)
			if err != nil {
				return err
			}

			runtimeRole := "server"
			if role == "foreign" {
				runtimeRole = "client"
			}

			expanded, err := expandMultiPortConfig(
				data,
				runtimeRole,
				r.TunnelPort,
				r.ClientPorts,
			)
			if err != nil {
				return fmt.Errorf(
					"multiport expansion failed: %w", err,
				)
			}

			if err := os.WriteFile(
				configPath, expanded, 0600,
			); err != nil {
				return err
			}
		}

		output, err := run(
			core, "validate-mvp",
			"--config", filepath.Join(dir, "config.json"),
		)

		if err != nil {
			return fmt.Errorf(
				"validation failed: %w: %s", err, output,
			)
		}
	}

	return nil
}

func findNativeCore() (string, error) {
	for _, path := range []string{
		"/usr/local/bin/netbridge-core",
	} {
		info, err := os.Lstat(path)

		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		if info.Mode().Perm()&0022 != 0 ||
			info.Mode().Perm()&0111 == 0 {
			continue
		}

		return path, nil
	}

	return "", fmt.Errorf("native core not found")
}

func promptValue(
	scanner *bufio.Scanner,
	out io.Writer,
	label string,
) (string, bool) {
	fmt.Fprint(out, label)

	if !scanner.Scan() {
		return "", false
	}

	value := strings.TrimSpace(scanner.Text())

	return value, value != ""
}

func deploymentWizard(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	if runtime.GOOS != "linux" {
		fmt.Fprintln(out, "Linux server required.")
		return
	}

	core, err := findNativeCore()

	if err != nil {
		fmt.Fprintln(out, err)
		return
	}

	fmt.Fprintln(out, "=== NATIVE DEPLOYMENT GENERATOR ===")
	fmt.Fprintln(out, "Generates files only; does not install services.")

	ip, ok := promptValue(scanner, out, "Server IP: ")
	if !ok {
		return
	}

	ports := make([]int, 3)

	for i, label := range []string{
		"Tunnel port: ",
		"Public TCP port: ",
		"Foreign local target port: ",
	} {
		value, ok := promptValue(scanner, out, label)
		if !ok {
			return
		}

		port, err := strconv.Atoi(normalize(value))
		if err != nil {
			fmt.Fprintln(out, "Invalid port.")
			return
		}

		ports[i] = port
	}

	path, ok := promptValue(
		scanner, out, "New absolute output directory: ",
	)

	if !ok {
		return
	}

	request := deploymentRequest{
		ServerIP:   ip,
		TunnelPort: ports[0],
		PublicPort: ports[1],
		TargetPort: ports[2],
		Output:     path,
	}

	if err := request.validate(); err != nil {
		fmt.Fprintln(out, err)
		return
	}

	fmt.Fprintln(out, "Core:", core)
	fmt.Fprintln(out, "Mode: mux")
	fmt.Fprintln(out, "Output:", path)
	fmt.Fprintln(out, "Private keys will be generated.")
	fmt.Fprint(out, "Type GENERATE to confirm: ")

	if !scanner.Scan() ||
		strings.TrimSpace(scanner.Text()) != "GENERATE" {
		fmt.Fprintln(out, "Cancelled.")
		return
	}

	if err := generatePair(core, request, runCommand); err != nil {
		fmt.Fprintln(out, "Generation failed:", err)
		fmt.Fprintln(out, "Do not install incomplete output.")
		return
	}

	fmt.Fprintln(out, "Deployment generated and config validated.")
	fmt.Fprintln(out, "Server package:", filepath.Join(path, "iran"))
	fmt.Fprintln(out, "Client package:", filepath.Join(path, "foreign"))
	fmt.Fprintln(out, "Keep private keys confidential.")
	fmt.Fprintln(out, "Services installed: NO")
}

func installationMenu(scanner *bufio.Scanner, out io.Writer) {
	for {
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "================================")
		fmt.Fprintln(out, "         INSTALL TUNNEL")
		fmt.Fprintln(out, "================================")
		fmt.Fprintln(out, "01. Install as Server")
		fmt.Fprintln(out, "02. Install as Client")
		fmt.Fprintln(out, "03. Advanced Installation")
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "00. Back")
		fmt.Fprint(out, "Select option: ")

		if !scanner.Scan() {
			return
		}

		switch normalize(scanner.Text()) {
		case "1", "01":
			quickInstallMenu(scanner, out, "iran")
			if rc35MainReturn {
				rc35MainReturn = false
				return
			}

		case "2", "02":
			quickInstallMenu(scanner, out, "foreign")
			if rc35MainReturn {
				rc35MainReturn = false
				return
			}

		case "3", "03":
			integratedAdvanced(scanner, out)

		case "0", "00", "q", "exit":
			return

		default:
			fmt.Fprintln(out, "Invalid option. Try again.")
		}
	}
}

func integratedPrepare(
	scanner *bufio.Scanner,
	out io.Writer,
	role string,
) {
	fmt.Fprintln(out, "")

	if role == "iran" {
		fmt.Fprintln(out, "=== SERVER ===")
	} else {
		fmt.Fprintln(out, "=== CLIENT ===")
	}

	fmt.Fprintln(out, "Prepare connection files.")
	fmt.Fprintln(out, "No running service will be changed.")
	fmt.Fprintln(out, "Automatic service installation is not enabled yet.")

	packagePath, ok := promptValue(
		scanner, out, "Connection file path",
	)
	if !ok || packagePath == "" {
		return
	}

	keyPath, ok := promptValue(
		scanner, out, "Security key file path",
	)
	if !ok || keyPath == "" {
		return
	}

	destination, ok := promptValue(
		scanner, out, "New private output directory",
	)
	if !ok || destination == "" {
		return
	}

	r := nativeStageRequest{
		Role:        role,
		PackagePath: packagePath,
		KeyPath:     keyPath,
		Destination: destination,
	}

	if err := r.validate(); err != nil {
		fmt.Fprintln(out, "Invalid settings:", err)
		return
	}

	confirmation, ok := promptValue(
		scanner, out, "Prepare connection? [y/N]",
	)

	if !ok || (confirmation != "y" && confirmation != "Y") {
		fmt.Fprintln(out, "Cancelled.")
		return
	}

	fmt.Fprintln(out, "[1/2] Checking connection files...")

	if err := stageNativeInstallation(r); err != nil {
		fmt.Fprintln(out, "[FAILED]", err)
		return
	}

	fmt.Fprintln(out, "[2/2] Connection files prepared.")
	fmt.Fprintln(out, "Output:", destination)
	fmt.Fprintln(out, "Service started: NO")
}

func integratedAdvanced(scanner *bufio.Scanner, out io.Writer) {
	for {
		fmt.Fprintln(out, "\nADVANCED INSTALLATION")
		fmt.Fprintln(out, "01. Generate Connection Files")
		fmt.Fprintln(out, "02. Export Secure Connection")
		fmt.Fprintln(out, "03. Offline Installation")
		fmt.Fprintln(out, "04. Prepare Iran Connection")
		fmt.Fprintln(out, "05. Prepare Foreign Connection")
		fmt.Fprintln(out, "00. Back")

		if !scanner.Scan() {
			return
		}

		switch normalize(scanner.Text()) {
		case "1", "01":
			deploymentWizard(scanner, out)
		case "2", "02":
			integratedExport(scanner, out)
		case "3", "03":
			offlineInstallationMenu(scanner, out)
		case "4", "04":
			integratedPrepare(scanner, out, "iran")
		case "5", "05":
			integratedPrepare(scanner, out, "foreign")
		case "0", "00":
			return
		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}

func integratedExport(
	scanner *bufio.Scanner,
	out io.Writer,
) {
	fmt.Fprintln(out, "01. Install as Server")
	fmt.Fprintln(out, "02. Install as Client")

	choice, ok := promptValue(
		scanner, out, "Select server",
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

	source, ok := promptValue(
		scanner, out, "Connection source directory",
	)
	if !ok {
		return
	}

	packages, ok := promptValue(
		scanner, out, "New connection output directory",
	)
	if !ok {
		return
	}

	keys, ok := promptValue(
		scanner, out, "New separate key directory",
	)
	if !ok {
		return
	}

	if err := separatedBundlePaths(packages, keys); err != nil {
		fmt.Fprintln(out, "Invalid output directories:", err)
		return
	}

	confirmation, ok := promptValue(
		scanner, out, "Export connection? [y/N]",
	)

	if !ok || (confirmation != "y" && confirmation != "Y") {
		fmt.Fprintln(out, "Cancelled.")
		return
	}

	if err := exportRoleBundle(
		source, role, packages, keys,
	); err != nil {
		fmt.Fprintln(out, "Export failed:", err)
		return
	}

	fmt.Fprintln(out, "Connection exported successfully.")
	fmt.Fprintln(out, "Connection files:", packages)
	fmt.Fprintln(out, "Security keys:", keys)
	fmt.Fprintln(out, "Transfer these files separately.")
}
