package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type pairingReadyWriter struct{ path string }

func (w pairingReadyWriter) Write(b []byte) (int, error) {
	// The existing workflow emits the key only after binding the listener.
	if !strings.Contains(string(b), "NBP2-") && !strings.Contains(string(b), "NBP3-") {
		return len(b), nil
	}
	tmp := w.path + ".tmp"
	if e := os.WriteFile(tmp, b, 0600); e != nil {
		return 0, e
	}
	if e := os.Rename(tmp, w.path); e != nil {
		return 0, e
	}
	return len(b), nil
}
func backgroundPairing(d deploymentRequest, work string, out io.Writer) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("Linux required")
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	exe, e = filepath.EvalSymlinks(exe)
	if e != nil {
		return e
	}
	unit := "netbridge-pairing-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	args := []string{"--unit=" + unit, "--collect", "--property=RuntimeMaxSec=13min", "--property=UMask=0077", "--property=StandardOutput=null", "--property=StandardError=null", exe, "pairing-worker", work, d.ServerIP, strconv.Itoa(d.TunnelPort), strconv.Itoa(d.PublicPort), d.TunnelName}
	if len(d.ClientPorts) > 1 {
		args = append(args, formatMultiPorts(d.ClientPorts))
	}
	if b, e := exec.Command("/usr/bin/systemd-run", args...).CombinedOutput(); e != nil {
		return fmt.Errorf("background start failed: %w: %s", e, b)
	}
	ready := filepath.Join(work, "pairing-ready")
	for i := 0; i < 300; i++ {
		if b, e := os.ReadFile(ready); e == nil {
			os.Remove(ready)
			for _, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(line, "NBP2-") || strings.HasPrefix(line, "NBP3-") {
					clearMenuScreen(out)
					uiPairingReady(out, d, line)
					return nil
				}
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = exec.Command("/usr/bin/systemctl", "stop", unit+".service").Run()
	return fmt.Errorf("background enrollment readiness not confirmed")
}
func runPairingWorker(args []string) error {
	if len(args) != 4 && len(args) != 5 && len(args) != 6 {
		return fmt.Errorf("invalid worker arguments")
	}
	if e := quickPlatformCheck(); e != nil {
		return e
	}
	work := args[0]
	if filepath.Dir(work) != "/var/lib" || !strings.HasPrefix(filepath.Base(work), "netbridge-setup.") {
		return fmt.Errorf("invalid workspace")
	}
	if e := checkPrivateDir(work); e != nil {
		return e
	}
	t, e := strconv.Atoi(args[2])
	if e != nil {
		return e
	}
	p, e := strconv.Atoi(args[3])
	if e != nil {
		return e
	}
	core, digest, e := currentEmbeddedCore()
	if e != nil {
		return e
	}
	defer clear(core)
	tunnelName := ""
	if len(args) >= 5 {
		tunnelName = args[4]
		if tunnelName != "" {
			if err := validateTunnelName(tunnelName); err != nil {
				return err
			}
		}
	}

	var ports []int
	if len(args) == 6 {
		var err error
		ports, err = parseMultiPorts(args[5], t)
		if err != nil {
			return err
		}
		if len(ports) < 2 || ports[0] != p {
			return fmt.Errorf("invalid worker port list")
		}
	}

	if _, err := rc364ControlPort(t, append(ports, p)); err != nil {
		return err
	}
	installer := func(request nativeInstallRequest) error {
		if err := nativeOfflineInstall(request); err != nil {
			return err
		}
		config := request.Package.Files["config.json"]
		peerPin, err := rc364ExtractPeerPin(config)
		if err != nil {
			return err
		}
		return rc364InstallControl(
			request, args[1], t,
			append(ports, p), peerPin,
		)
	}
	return rc3IranWorkflow(core, digest, deploymentRequest{ClientPorts: ports, TunnelName: tunnelName, ServerIP: args[1], TunnelPort: t, PublicPort: p, TargetPort: p, Output: filepath.Join(work, "pair")}, work, runCommand, installer, pairingReadyWriter{filepath.Join(work, "pairing-ready")})
}
