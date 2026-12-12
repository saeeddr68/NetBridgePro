package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Generate only a configuration template using the verified existing Core.
// The throwaway identities never leave this private workspace.
func rc3Template(core []byte, digest string, p pairingKey, role string, work string) ([]byte, string, error) {
	return rc3MultiPortTemplate(core, digest, p, role, work, nil)
}

func rc3MultiPortTemplate(core []byte, digest string, p pairingKey, role string, work string, ports []int) ([]byte, string, error) {
	if err := validateCoreDigest(core, digest); err != nil {
		return nil, "", err
	}
	if err := checkPrivateDir(work); err != nil {
		return nil, "", err
	}
	exe := filepath.Join(work, "verified-core")
	if err := writePrivateFile(exe, core); err != nil {
		return nil, "", err
	}
	defer os.Remove(exe)
	if err := os.Chmod(exe, 0700); err != nil {
		return nil, "", err
	}
	d := deploymentRequest{ClientPorts: ports, ServerIP: p.IP, TunnelPort: p.TunnelPort, PublicPort: p.ConfigPort, TargetPort: p.ConfigPort, Output: filepath.Join(work, "pair")}
	defer os.RemoveAll(d.Output)
	if err := generatePair(exe, d, runCommand); err != nil {
		return nil, "", err
	}
	own, err := loadRoleDirectory(filepath.Join(d.Output, role), role)
	if err != nil {
		return nil, "", err
	}
	defer clearRoleFiles(own)
	peerRole := "iran"
	if role == "iran" {
		peerRole = "foreign"
	}
	peer, err := loadRoleDirectory(filepath.Join(d.Output, peerRole), peerRole)
	if err != nil {
		return nil, "", err
	}
	defer clearRoleFiles(peer)
	fp, err := pairingFingerprint(peer.Files["node.crt"])
	if err != nil {
		return nil, "", err
	}
	return bytes.Clone(own.Files["config.json"]), fp, nil
}

func rc3Replace(config []byte, oldFP, newFP string) ([]byte, error) {
	for _, s := range []string{oldFP, newFP} {
		b, e := hex.DecodeString(s)
		if e != nil || len(b) != sha256.Size {
			return nil, fmt.Errorf("invalid fingerprint")
		}
	}
	if strings.EqualFold(oldFP, newFP) || len(config) > 128*1024 {
		return nil, fmt.Errorf("invalid template")
	}
	dec := json.NewDecoder(bytes.NewReader(config))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return nil, fmt.Errorf("trailing config data")
	}
	count := 0
	var walk func(any)
	walk = func(v any) {
		switch n := v.(type) {
		case map[string]any:
			for k, c := range n {
				if s, ok := c.(string); ok {
					key := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(k))
					if (key == "fingerprint" || key == "serverfingerprint") && strings.EqualFold(s, oldFP) {
						n[k] = newFP
						count++
					}
				} else {
					walk(c)
				}
			}
		case []any:
			for _, c := range n {
				walk(c)
			}
		}
	}
	walk(doc)
	if count != 1 {
		return nil, fmt.Errorf("expected one Core fingerprint, found %d", count)
	}
	return json.MarshalIndent(doc, "", "  ")
}
func rc3Package(role string, template []byte, oldFP, newFP string, ca, cert, key []byte) (secureRolePackage, error) {
	cfg, err := rc3Replace(template, oldFP, newFP)
	if err != nil {
		return secureRolePackage{}, err
	}
	p := secureRolePackage{Version: 1, Role: role, Files: map[string][]byte{"config.json": cfg, "ca.crt": bytes.Clone(ca), "node.crt": bytes.Clone(cert), "node.key": bytes.Clone(key)}}
	if err := validateRoleCertificates(p, time.Now()); err != nil {
		clearRoleFiles(p)
		return secureRolePackage{}, err
	}
	return p, nil
}

// The listener is closed before activation; the authenticated connection remains
// open until local installation succeeds. No success response on install failure.
func rc3ServeOne(raw net.Conn, listener net.Listener, config *tls.Config, auth *pairingAuthorization, ca *pairingAuthority, server pairingIdentity, install func([]byte) error) (bool, error) {
	defer raw.Close()
	deadline := time.Now().Add(pairingNetworkTimeout)
	if auth.expires.Before(deadline) {
		deadline = auth.expires
	}
	if err := raw.SetDeadline(deadline); err != nil {
		return false, err
	}
	conn := tls.Server(raw, config)
	if err := conn.Handshake(); err != nil {
		return false, err
	}
	var req pairingEnrollmentRequest
	if err := pairingReadMessage(conn, &req); err != nil {
		return false, err
	}
	defer clear(req.CSR)
	if err := auth.consumeAgreement(req.Token, req.Agreement, time.Now()); err != nil {
		return false, err
	}
	cert, err := ca.signCSR(req.CSR, time.Now())
	if err != nil {
		return true, err
	}
	if err := listener.Close(); err != nil {
		return true, err
	}
	if err := raw.SetDeadline(time.Now().Add(2 * time.Minute)); err != nil {
		return true, err
	}
	if err := install(cert); err != nil {
		return true, err
	}
	return true, json.NewEncoder(conn).Encode(pairingEnrollmentResponse{Agreement: enrollmentAgreementText(auth.agreement), CA: ca.pem, Certificate: cert, ServerCertificate: server.cert})
}
func rc3IranWorkflow(core []byte, digest string, d deploymentRequest, work string, _ commandRunner, install func(nativeInstallRequest) error, out io.Writer) error {
	defer os.RemoveAll(work)
	if err := d.validate(); err != nil {
		return err
	}
	if install == nil {
		return fmt.Errorf("installer unavailable")
	}
	now := time.Now()
	ca, err := newPairingAuthority(now)
	if err != nil {
		return err
	}
	server, err := ca.serverIdentity(net.ParseIP(d.ServerIP), now)
	if err != nil {
		return err
	}
	defer clear(server.key)
	fp, err := pairingFingerprint(server.cert)
	if err != nil {
		return err
	}
	p, err := newPairingKey(d.ServerIP, d.TunnelPort, d.PublicPort, fp, now)
	if err != nil {
		return err
	}
	template, oldFP, err := rc3MultiPortTemplate(core, digest, p, "iran", work, d.ClientPorts)
	if err != nil {
		return err
	}
	// Start the ten-minute lifetime only after template preparation.
	now = time.Now()
	p, err = newPairingKey(d.ServerIP, d.TunnelPort, d.PublicPort, fp, now)
	if err != nil {
		return err
	}
	ports := d.ClientPorts
	if ports == nil {
		ports = []int{d.PublicPort}
	}

	multiKey := multiPortPairingKey{
		Base:  p,
		Ports: ports,
	}

	auth, err := newMultiPortAuthorization(multiKey, now)
	if err != nil {
		return err
	}
	defer auth.revoke()
	cfg, err := pairingServerTLS(server)
	if err != nil {
		return err
	}
	l, err := net.ListenTCP("tcp", &net.TCPAddr{Port: d.TunnelPort})
	if err != nil {
		return err
	}
	defer l.Close()
	if err := l.SetDeadline(time.Unix(p.Expires, 0)); err != nil {
		return err
	}
	encoded, err := encodeMultiPortPairing(multiKey, now)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Pairing Key (private, one use, 10 minutes):\n"+encoded+"\nWaiting for Client...")
	for {
		raw, err := l.Accept()
		if err != nil {
			return fmt.Errorf("pairing listener ended: %w", err)
		}
		consumed, err := rc3ServeOne(raw, l, cfg, auth, ca, server, func(client []byte) error {
			clientFP, e := pairingFingerprint(client)
			if e != nil {
				return e
			}
			pkg, e := rc3Package("iran", template, oldFP, clientFP, ca.pem, server.cert, server.key)
			if e != nil {
				return e
			}
			defer clearRoleFiles(pkg)
			if err := checkInstallMultiPorts(d.TunnelPort, ports); err != nil {
				return err
			}
			request := nativeInstallRequest{
				TunnelName: d.TunnelName,
				Role:       "iran",
				Core:       core,
				SHA256:     digest,
				Package:    pkg,
			}
			if err := install(request); err != nil {
				return err
			}
			return nil
		})
		if consumed {
			return err
		}
		if time.Now().Unix() >= p.Expires {
			return fmt.Errorf("pairing expired")
		}
	}
}
func rc3Foreign(scanner *bufio.Scanner, out io.Writer) {
	uiHeading(out, "SMART INSTALLATION / CLIENT")

	tunnelName, ok := promptTunnelName(scanner, out)
	if !ok {
		return
	}
	core, digest, ok := quickReadCore(scanner, out)
	if !ok {
		return
	}
	defer clear(core)
	value, ok := promptValue(scanner, out, "Pairing Key: ")
	if !ok {
		return
	}
	multiKey, err := decodeMultiPortPairing(value, time.Now())
	if err != nil {
		fmt.Fprintln(out, "Pairing key rejected")
		return
	}
	p := multiKey.Base
	if _, err := rc364ControlPort(p.TunnelPort, multiKey.Ports); err != nil {
		fmt.Fprintln(out, err)
		return
	}
	fmt.Fprintln(out, "Role:", formatTunnelRole("client", tunnelName))
	fmt.Fprintln(out, "Tunnel port:", p.TunnelPort)
	fmt.Fprintln(out, "Client target ports:", formatMultiPorts(multiKey.Ports))

	if !quickConfirm(scanner, out) {
		return
	}
	work, err := quickWorkspace()
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	defer os.RemoveAll(work)
	template, oldFP, err := rc3MultiPortTemplate(core, digest, p, "foreign", work, multiKey.Ports)
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	response, key, err := multiPortEnrollmentDial(multiKey)
	if err != nil {
		fmt.Fprintln(out, "Enrollment failed:", err)
		return
	}
	defer clear(key)
	pkg, err := rc3Package("foreign", template, oldFP, p.Fingerprint, response.CA, response.Certificate, key)
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	defer clearRoleFiles(pkg)
	request := nativeInstallRequest{
		TunnelName: tunnelName,
		Role:       "foreign",
		Core:       core,
		SHA256:     digest,
		Package:    pkg,
	}
	if err := nativeOfflineInstall(request); err != nil {
		fmt.Fprintln(out, "Foreign installation failed:", err)
		return
	}
	clearMenuScreen(out)
	if err := rc364InstallControl(
		request, p.IP, p.TunnelPort,
		multiKey.Ports, p.Fingerprint,
	); err != nil {
		fmt.Fprintln(out, "Tunnel installed; live control failed:", err)
		uiContinue(scanner, out)
		return
	}
	uiHeading(out, "INSTALLATION COMPLETE / CLIENT")
	fmt.Fprintln(out, "[PASS] Authenticated live control connected")
	fmt.Fprintln(out, "Role:", formatTunnelRole("client", tunnelName))
	fmt.Fprintln(out, "[PASS] Pairing authentication and certificate verification")
	fmt.Fprintln(out, "[PASS] Native installation completed")
	quickSuccess(out)
	uiContinue(scanner, out)
}

// Retain strconv as a compile-time check for port formatting compatibility.
var _ = strconv.Itoa
