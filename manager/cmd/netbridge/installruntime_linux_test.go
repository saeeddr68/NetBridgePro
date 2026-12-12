//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeRealInstaller(t *testing.T) {
	if os.Getenv("NETBRIDGE_REAL_INSTALL_TEST") != "YES" {
		t.Skip("explicit laboratory execution required")
	}

	if os.Geteuid() != 0 {
		t.Fatal("root required")
	}

	const base = "/var/lib/netbridge-v1-install.MsvdrDVU"
	const corePath = base + "/bin/netbridge-core-linux-amd64"

	if err := nativeTrustedDirectory(base); err != nil {
		t.Fatal(err)
	}

	core, err := readOfflineCore(corePath)
	if err != nil {
		t.Fatal(err)
	}

	const expected = "5d44ace2c0050762f883e3baefe074d32a94d27249862e706c0e42f45e399cea"

	sum := sha256.Sum256(core)

	if hex.EncodeToString(sum[:]) != expected {
		t.Fatal("unexpected laboratory core digest")
	}

	work, err := os.MkdirTemp(base, "runtime-")
	if err != nil {
		t.Fatal(err)
	}

	t.Log("Laboratory:", work)

	token := fmt.Sprintf("%d", time.Now().UnixNano())

	type instance struct {
		role      string
		name      string
		layout    nativeInstallLayout
		installed bool
	}

	instances := make([]*instance, 0, 2)

	t.Cleanup(func() {
		safe := true

		for i := len(instances) - 1; i >= 0; i-- {
			item := instances[i]

			if !item.installed {
				if _, err := os.Lstat(item.layout.UnitPath); err == nil {
					t.Errorf("Retained installation requires inspection: %s", item.name)
					safe = false
				}
				continue
			}

			if _, err := runCommand(
				"/usr/bin/systemctl", "stop", item.name,
			); err != nil {
				t.Errorf("Stop failed: %s: %v", item.name, err)
				safe = false
				continue
			}

			state, err := runCommand(
				"/usr/bin/systemctl", "show", item.name,
				"-p", "ActiveState",
				"-p", "MainPID",
			)

			if err != nil ||
				!strings.Contains(state, "MainPID=0") ||
				!(strings.Contains(state, "ActiveState=inactive") ||
					strings.Contains(state, "ActiveState=failed")) {
				t.Errorf("Shutdown unconfirmed: %s", item.name)
				safe = false
				continue
			}

			if err := os.Remove(item.layout.UnitPath); err != nil {
				t.Error(err)
				safe = false
			}
		}

		if _, err := runCommand(
			"/usr/bin/systemctl", "daemon-reload",
		); err != nil {
			t.Error(err)
			safe = false
		}

		if safe {
			if err := os.RemoveAll(work); err != nil {
				t.Error(err)
			} else {
				t.Log("Laboratory files removed")
			}
		} else {
			t.Log("Laboratory retained:", work)
		}
	})

	// Reserve three independent loopback ports.
	reservations := make([]net.Listener, 0, 3)

	defer func() {
		for _, listener := range reservations {
			listener.Close()
		}
	}()

	ports := make([]int, 0, 3)

	for i := 0; i < 3; i++ {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		reservations = append(reservations, listener)
		ports = append(ports, listener.Addr().(*net.TCPAddr).Port)
	}

	tunnelPort := ports[0]
	publicPort := ports[1]
	targetPort := ports[2]

	pair := filepath.Join(work, "pair")

	output, err := runCommand(
		corePath, "init",
		"--mode", "mux",
		"--server-ip", "127.0.0.1",
		"--tunnel-port", fmt.Sprint(tunnelPort),
		"--listen-port", fmt.Sprint(publicPort),
		"--target-port", fmt.Sprint(targetPort),
		"--output", pair,
	)

	if err != nil {
		t.Fatalf("Pair generation failed: %v: %s", err, output)
	}

	// Ensure the server exposes only loopback listeners.
	iranConfig := filepath.Join(pair, "iran", "config.json")

	data, err := os.ReadFile(iranConfig)
	if err != nil {
		t.Fatal(err)
	}

	var config map[string]json.RawMessage

	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}

	config["listen"], _ = json.Marshal(
		fmt.Sprintf("127.0.0.1:%d", tunnelPort),
	)

	var mappings []map[string]json.RawMessage

	if err := json.Unmarshal(config["mappings"], &mappings); err != nil {
		t.Fatal(err)
	}

	if len(mappings) != 1 {
		t.Fatal("unexpected mapping count")
	}

	mappings[0]["listen"], _ = json.Marshal(
		fmt.Sprintf("127.0.0.1:%d", publicPort),
	)

	config["mappings"], err = json.Marshal(mappings)
	if err != nil {
		t.Fatal(err)
	}

	data, err = json.MarshalIndent(config, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(iranConfig, data, 0600); err != nil {
		t.Fatal(err)
	}

	// Keep the target port reserved by a real echo server.
	target := reservations[2]

	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}

			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(20 * time.Second))

				buffer := make([]byte, 4096)

				for {
					n, err := c.Read(buffer)

					if n > 0 {
						if _, writeErr := c.Write(buffer[:n]); writeErr != nil {
							return
						}
					}

					if err != nil {
						return
					}
				}
			}(conn)
		}
	}()

	reservations[0].Close()
	reservations[1].Close()

	for _, role := range []string{"iran", "foreign"} {
		dir := filepath.Join(work, role)

		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}

		name := "netbridge-lab-" + token + "-" + role + ".service"

		item := &instance{
			role: role,
			name: name,
			layout: nativeInstallLayout{
				ConfigDir: filepath.Join(dir, "config"),
				CorePath:  filepath.Join(dir, "core"),
				UnitPath:  filepath.Join("/run/systemd/system", name),
				LockPath:  filepath.Join(dir, "install.lock"),
			},
		}

		instances = append(instances, item)

		bundle, err := loadRoleDirectory(
			filepath.Join(pair, role), role,
		)
		if err != nil {
			t.Fatal(err)
		}

		request := nativeInstallRequest{
			Role:    role,
			Core:    core,
			SHA256:  expected,
			Package: bundle,
		}

		err = nativeLinuxInstallAt(
			request, item.layout, item.name,
		)

		clearRoleFiles(bundle)

		if err != nil {
			t.Fatalf("%s installation failed: %v", role, err)
		}

		item.installed = true

		t.Log(role, "actual systemd installation: PASS")

		for _, file := range roleFiles {
			info, err := os.Stat(
				filepath.Join(item.layout.ConfigDir, file),
			)

			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("incorrect permissions: %s/%s", role, file)
			}
		}
	}

	address := fmt.Sprintf("127.0.0.1:%d", publicPort)

	payload := []byte("NetBridge real installer connectivity test")

	connected := false
	deadline := time.Now().Add(30 * time.Second)

	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout(
			"tcp4", address, 2*time.Second,
		)

		if err == nil {
			conn.SetDeadline(time.Now().Add(2 * time.Second))

			_, err = conn.Write(payload)

			if err == nil {
				received := make([]byte, 0, len(payload))
				buffer := make([]byte, len(payload))

				for len(received) < len(payload) {
					n, readErr := conn.Read(buffer)

					received = append(received, buffer[:n]...)

					if readErr != nil {
						break
					}
				}

				connected = string(received) == string(payload)
			}

			conn.Close()

			if connected {
				break
			}
		}

		time.Sleep(time.Second)
	}

	if !connected {
		t.Fatal("End-to-end connectivity failed")
	}

	t.Log("End-to-end data integrity: PASS")

	for _, item := range instances {
		state, err := runCommand(
			"/usr/bin/systemctl", "show", item.name,
			"-p", "ActiveState",
			"-p", "MainPID",
			"-p", "NRestarts",
		)

		if err != nil ||
			!strings.Contains(state, "ActiveState=active") ||
			!strings.Contains(state, "NRestarts=0") {
			t.Fatalf("Service health failed: %s", item.name)
		}

		t.Log(item.role, state)
	}
}
