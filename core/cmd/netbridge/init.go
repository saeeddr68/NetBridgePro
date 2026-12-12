package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/security"
)

func runInit(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(errOut)

	host := fs.String("server-ip", "", "Iran server IP")
	tunnel := fs.Int("tunnel-port", 8443, "Tunnel port")
	listen := fs.Int("listen-port", 8080, "Public TCP port")
	target := fs.Int("target-port", 443, "Foreign local TCP port")
	output := fs.String("output", "", "New output directory")
	mode := fs.String("mode", "", "Runtime mode: legacy or mux")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if fs.NArg() != 0 || *output == "" {
		fmt.Fprintln(errOut, "Output directory is required")
		return 2
	}

	if *mode != "" && *mode != mvpconfig.ModeLegacy &&
		*mode != mvpconfig.ModeMux {
		fmt.Fprintln(errOut, "Invalid runtime mode")
		return 2
	}

	ip := net.ParseIP(*host)

	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		fmt.Fprintln(errOut, "Invalid server IP")
		return 2
	}

	for _, p := range []int{*tunnel, *listen, *target} {
		if p < 1 || p > 65535 {
			fmt.Fprintln(errOut, "Invalid port")
			return 2
		}
	}

	if *tunnel == *listen {
		fmt.Fprintln(errOut, "Tunnel and public port must differ")
		return 2
	}

	err := generateDeploymentWithMode(
		ip, *tunnel, *listen, *target, *output, *mode,
	)

	if err != nil {
		fmt.Fprintln(errOut, "Initialization failed:", err)
		return 1
	}

	fmt.Fprintln(out, "Deployment generated successfully")
	fmt.Fprintln(out, "Iran server:", filepath.Join(*output, "iran"))
	fmt.Fprintln(out, "Foreign client:", filepath.Join(*output, "foreign"))
	fmt.Fprintln(out, "Keep private keys confidential")

	return 0
}

func generateDeployment(
	ip net.IP,
	tunnelPort, listenPort, targetPort int,
	output string,
) error {
	return generateDeploymentWithMode(
		ip, tunnelPort, listenPort, targetPort,
		output, "",
	)
}

func generateDeploymentWithMode(
	ip net.IP,
	tunnelPort, listenPort, targetPort int,
	output, mode string,
) error {
	if mode != "" && mode != mvpconfig.ModeLegacy &&
		mode != mvpconfig.ModeMux {
		return fmt.Errorf("invalid runtime mode")
	}
	ca, err := security.NewAuthority("NetBridge Private CA")
	if err != nil {
		return err
	}

	serverID, err := ca.Issue(
		"iran-server",
		security.RoleServer,
		nil,
		[]net.IP{ip},
	)
	if err != nil {
		return err
	}

	clientID, err := ca.Issue(
		"foreign-01",
		security.RoleClient,
		nil,
		nil,
	)
	if err != nil {
		return err
	}

	serverFP, err := security.FingerprintPEM(
		serverID.CertificatePEM,
	)
	if err != nil {
		return err
	}

	clientFP, err := security.FingerprintPEM(
		clientID.CertificatePEM,
	)
	if err != nil {
		return err
	}

	target := net.JoinHostPort(
		"127.0.0.1",
		strconv.Itoa(targetPort),
	)

	serverConfig := mvpconfig.Config{
		Mode:      mode,
		Role:      "server",
		Transport: "tcp-tls",
		Listen: net.JoinHostPort(
			"", strconv.Itoa(tunnelPort),
		),
		TLS: mvpconfig.TLSConfig{
			CAFile:   "/etc/netbridge/ca.crt",
			CertFile: "/etc/netbridge/node.crt",
			KeyFile:  "/etc/netbridge/node.key",
		},
		Nodes: []mvpconfig.Node{
			{
				ID:          "foreign-01",
				Enabled:     true,
				Fingerprint: clientFP,
			},
		},
		Mappings: []mvpconfig.Mapping{
			{
				Name:     "tcp-main",
				NodeID:   "foreign-01",
				Protocol: "tcp",
				Listen: net.JoinHostPort(
					"", strconv.Itoa(listenPort),
				),
				Target: target,
			},
		},
	}

	clientConfig := mvpconfig.Config{
		Mode:      mode,
		Role:      "client",
		Transport: "tcp-tls",
		Remote: net.JoinHostPort(
			ip.String(),
			strconv.Itoa(tunnelPort),
		),
		NodeID: "foreign-01",
		TLS: mvpconfig.TLSConfig{
			CAFile:            "/etc/netbridge/ca.crt",
			CertFile:          "/etc/netbridge/node.crt",
			KeyFile:           "/etc/netbridge/node.key",
			ServerName:        ip.String(),
			ServerFingerprint: serverFP,
		},
		Mappings: []mvpconfig.Mapping{
			{
				Name:     "tcp-main",
				NodeID:   "foreign-01",
				Protocol: "tcp",
				Target:   target,
			},
		},
	}

	if err := serverConfig.Validate(); err != nil {
		return err
	}

	if err := clientConfig.Validate(); err != nil {
		return err
	}

	// Never overwrite an existing deployment.
	if err := os.Mkdir(output, 0700); err != nil {
		return err
	}

	complete := false

	defer func() {
		if !complete {
			os.RemoveAll(output)
		}
	}()

	if err := writeDeployment(
		filepath.Join(output, "iran"),
		ca.CertificatePEM,
		serverID,
		&serverConfig,
	); err != nil {
		return err
	}

	if err := writeDeployment(
		filepath.Join(output, "foreign"),
		ca.CertificatePEM,
		clientID,
		&clientConfig,
	); err != nil {
		return err
	}

	complete = true
	return nil
}

func writeDeployment(
	dir string,
	ca []byte,
	id *security.Identity,
	cfg *mvpconfig.Config,
) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	files := map[string][]byte{
		"ca.crt":      ca,
		"node.crt":    id.CertificatePEM,
		"node.key":    id.PrivateKeyPEM,
		"config.json": data,
	}

	for name, content := range files {
		if err := os.WriteFile(
			filepath.Join(dir, name),
			content,
			0600,
		); err != nil {
			return err
		}
	}

	return nil
}
