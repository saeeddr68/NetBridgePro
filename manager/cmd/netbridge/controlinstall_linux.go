//go:build linux

package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const rc364ControlUnit = "netbridge-control.service"
const rc364ControlUnitPath = "/etc/systemd/system/netbridge-control.service"
const rc364ControlBinary = "/usr/local/bin/netbridge-control-manager"

func init() {
	rc364InstallControl = rc364LinuxInstallControl
}

func rc364System(args ...string) error {
	ctx, cancel := context.WithTimeout(
		context.Background(), 45*time.Second,
	)
	defer cancel()

	output, err := exec.CommandContext(
		ctx, "/usr/bin/systemctl", args...,
	).CombinedOutput()

	if err != nil {
		return fmt.Errorf(
			"systemctl %v: %w: %s", args, err, output,
		)
	}

	return nil
}

func rc364WriteNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(
		path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode,
	)
	if err != nil {
		return err
	}

	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()

	if writeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(path)
		return fmt.Errorf("write failed: %s", path)
	}

	return nil
}

func rc364LinuxInstallControl(
	request nativeInstallRequest,
	ip string,
	tunnel int,
	ports []int,
	peerPin string,
) (result error) {

	if os.Geteuid() != 0 {
		return fmt.Errorf("root required")
	}

	port, err := rc364ControlPort(tunnel, ports)
	if err != nil {
		return err
	}

	parsed := net.ParseIP(ip)
	if parsed == nil {
		return fmt.Errorf("invalid control address")
	}

	pin, err := hex.DecodeString(peerPin)
	if err != nil || len(pin) != 32 {
		return fmt.Errorf("invalid peer certificate pin")
	}

	role := "client"
	expectedRole := "Client"

	switch request.Role {
	case "iran":
		role = "server"
		expectedRole = "Server"
	case "foreign":
	default:
		return fmt.Errorf("invalid installation role")
	}

	address := net.JoinHostPort(
		parsed.String(), strconv.Itoa(port),
	)

	settings, err := parseControlServiceSettings(
		[]string{role, address},
	)
	if err != nil {
		return err
	}

	for _, path := range []string{
		controlServicePKI,
		controlServiceState,
		controlIPCDir,
		rc364ControlUnitPath,
		rc364ControlBinary,
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return fmt.Errorf(
				"control installation path exists: %s", path,
			)
		}

		if err := nativeTrustedDirectory(
			filepath.Dir(path),
		); err != nil {
			return err
		}
	}

	if role == "server" {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			return fmt.Errorf("control port unavailable: %w", err)
		}
		listener.Close()
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}

	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return err
	}

	if err := managedTrustedFile(executable, true); err != nil {
		return err
	}

	manager, err := os.ReadFile(executable)
	if err != nil {
		return err
	}

	if len(manager) == 0 || len(manager) > 256*1024*1024 {
		return fmt.Errorf("invalid manager binary size")
	}

	created := []string{}
	unitCreated := false

	defer func() {
		if result == nil {
			return
		}

		if unitCreated {
			if err := rc364System("stop", rc364ControlUnit); err != nil {
				result = fmt.Errorf(
					"%v; control rollback stop failed: %w", result, err,
				)
				return
			}
			if err := rc364System("disable", rc364ControlUnit); err != nil {
				result = fmt.Errorf(
					"%v; control rollback disable failed: %w", result, err,
				)
				return
			}
		}

		for i := len(created) - 1; i >= 0; i-- {
			if err := os.Remove(created[i]); err != nil &&
				!os.IsNotExist(err) {
				result = fmt.Errorf(
					"%v; retained %s: %w", result, created[i], err,
				)
			}
		}

		if unitCreated {
			if err := rc364System("daemon-reload"); err != nil {
				result = fmt.Errorf("%v; reload failed: %w", result, err)
			}
		}
	}()

	if err := os.Mkdir(controlServicePKI, 0700); err != nil {
		return err
	}

	created = append(created, controlServicePKI)

	for _, name := range []string{
		"ca.crt", "node.crt", "node.key",
	} {
		data := request.Package.Files[name]

		if len(data) == 0 {
			return fmt.Errorf("missing control identity: %s", name)
		}

		path := filepath.Join(controlServicePKI, name)

		if err := rc364WriteNew(path, data, 0600); err != nil {
			return err
		}

		created = append(created, path)
	}

	pinPath := filepath.Join(
		controlServicePKI, "peer.sha256",
	)

	if err := rc364WriteNew(
		pinPath, []byte(strings.ToLower(peerPin)+"\n"), 0600,
	); err != nil {
		return err
	}

	created = append(created, pinPath)

	if _, err := controlServiceLoadTLS(
		controlServicePKI, settings,
	); err != nil {
		return fmt.Errorf("control TLS validation: %w", err)
	}

	if err := rc364WriteNew(
		rc364ControlBinary, manager, 0700,
	); err != nil {
		return err
	}

	created = append(created, rc364ControlBinary)

	unit := fmt.Sprintf(`[Unit]
Description=NetBridge authenticated live control
After=network-online.target netbridge.service
Wants=network-online.target

[Service]
Type=simple
User=root
UMask=0077
ExecStart=%s control-service %s %s
Restart=on-failure
RestartSec=3
TimeoutStopSec=30
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
`, rc364ControlBinary, role, address)

	if err := rc364WriteNew(
		rc364ControlUnitPath, []byte(unit), 0644,
	); err != nil {
		return err
	}

	created = append(created, rc364ControlUnitPath)
	unitCreated = true

	if err := rc364System("daemon-reload"); err != nil {
		return err
	}

	if err := rc364System(
		"enable", "--now", rc364ControlUnit,
	); err != nil {
		return err
	}

	deadline := time.Now().Add(40 * time.Second)

	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(
			context.Background(), 3*time.Second,
		)

		response, queryErr := controlIPCQuery(
			ctx,
			filepath.Join(controlIPCDir, "control.sock"),
			controlIPCRequest{
				Version: 1,
				Action:  "status",
			},
		)

		cancel()

		if queryErr == nil &&
			response.OK &&
			response.Role == expectedRole {

			if role == "server" {
				return nil
			}

			if response.Connected {
				return nil
			}
		}

		time.Sleep(500 * time.Millisecond)
	}

	return fmt.Errorf(
		"live control readiness not confirmed: %s", role,
	)
}
