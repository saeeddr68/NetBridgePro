package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func installerCommand(choice string) string {
	switch strings.TrimSpace(choice) {
	case "1", "01":
		return "install-iran"
	case "2", "02":
		return "install-foreign"
	case "3", "03":
		return "status"
	case "4", "04":
		return "validate"
	default:
		return ""
	}
}

func findInstaller() (string, error) {
	path := "/usr/local/lib/netbridge/netbridge.sh"

	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("trusted installer not found: %w", err)
	}

	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("installer must be a regular file")
	}

	if info.Mode().Perm()&0022 != 0 {
		return "", fmt.Errorf("installer permissions are unsafe")
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return "", fmt.Errorf("installer symlink path rejected")
	}

	return path, nil
}

func installationWizard(
	scanner *bufio.Scanner,
	out io.Writer,
	color bool,
	input io.Reader,
) {
	fmt.Fprintln(out, paint(cyan,
		"\n=== INSTALLATION WIZARD ===", color))

	fmt.Fprintln(out, "01  Install Iran Server")
	fmt.Fprintln(out, "02  Install Foreign Server")
	fmt.Fprintln(out, "03  Check Installation Status")
	fmt.Fprintln(out, "04  Validate Configuration")
	fmt.Fprintln(out, "00  Back to Main Menu")

	fmt.Fprint(out, "Select an option: ")

	if !scanner.Scan() {
		return
	}

	choice := strings.TrimSpace(scanner.Text())

	if choice == "0" || choice == "00" {
		return
	}

	command := installerCommand(choice)

	if command == "" {
		fmt.Fprintln(out, "Invalid installation option.")
		return
	}

	if runtime.GOOS != "linux" {
		fmt.Fprintln(out,
			"Installation management is available on Linux.")
		return
	}

	if command == "install-iran" ||
		command == "install-foreign" {

		terminal, ok := input.(*os.File)
		if !ok {
			fmt.Fprintln(out, "Interactive terminal required.")
			return
		}

		info, err := terminal.Stat()
		if err != nil ||
			info.Mode()&os.ModeCharDevice == 0 {
			fmt.Fprintln(out, "Interactive terminal required.")
			return
		}

		fmt.Fprintln(out,
			"Installation requires the trusted deployment package.")

		fmt.Fprintln(out,
			"Direct installation is disabled until package integration is verified.")

		return
	}

	script, err := findInstaller()
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		ctx, "/bin/bash", script, command,
	)

	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Run(); err != nil {
		fmt.Fprintln(out, "Management command failed:", err)
		return
	}

	fmt.Fprintln(out, "Management command completed.")
}
