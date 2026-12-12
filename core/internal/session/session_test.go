package session

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/security"
)

func testConfigs(t *testing.T) (
	mvpconfig.Config, mvpconfig.Config,
) {
	t.Helper()

	ca, err := security.NewAuthority("Session Test CA")
	if err != nil {
		t.Fatal(err)
	}

	server, err := ca.Issue(
		"server",
		security.RoleServer,
		[]string{"server.example.test"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	client, err := ca.Issue(
		"client", security.RoleClient, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	serverFP, err := security.FingerprintPEM(
		server.CertificatePEM,
	)
	if err != nil {
		t.Fatal(err)
	}

	clientFP, err := security.FingerprintPEM(
		client.CertificatePEM,
	)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)

		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}

		return path
	}

	caFile := write("ca.pem", ca.CertificatePEM)

	s := mvpconfig.Config{
		Role:      "server",
		Transport: "tcp-tls",
		Listen:    ":8443",
		TLS: mvpconfig.TLSConfig{
			CAFile:   caFile,
			CertFile: write("server.pem", server.CertificatePEM),
			KeyFile:  write("server.key", server.PrivateKeyPEM),
		},
		Nodes: []mvpconfig.Node{
			{
				ID:          "node-01",
				Enabled:     true,
				Fingerprint: clientFP,
			},
		},
		Mappings: []mvpconfig.Mapping{
			{
				Name:     "test-tcp",
				NodeID:   "node-01",
				Protocol: "tcp",
				Listen:   ":20001",
				Target:   "127.0.0.1:443",
			},
		},
	}

	c := mvpconfig.Config{
		Role:      "client",
		Transport: "tcp-tls",
		Remote:    "127.0.0.1:8443",
		NodeID:    "node-01",
		TLS: mvpconfig.TLSConfig{
			CAFile:            caFile,
			CertFile:          write("client.pem", client.CertificatePEM),
			KeyFile:           write("client.key", client.PrivateKeyPEM),
			ServerName:        "server.example.test",
			ServerFingerprint: serverFP,
		},
		Mappings: []mvpconfig.Mapping{
			{
				Name:     "test-tcp",
				NodeID:   "node-01",
				Protocol: "tcp",
				Target:   "127.0.0.1:443",
			},
		},
	}

	return s, c
}

func establishPair(
	t *testing.T,
	server, client *Endpoint,
) (*Session, *Session, error, error) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(), 5*time.Second,
	)
	defer cancel()

	type result struct {
		s   *Session
		err error
	}

	results := make(chan result, 1)

	go func() {
		raw, err := listener.Accept()
		if err != nil {
			results <- result{nil, err}
			return
		}

		s, err := server.Establish(ctx, raw)
		results <- result{s, err}
	}()

	raw, err := net.DialTimeout(
		"tcp", listener.Addr().String(), time.Second,
	)

	if err != nil {
		t.Fatal(err)
	}

	c, clientErr := client.Establish(ctx, raw)

	select {
	case r := <-results:
		return r.s, c, r.err, clientErr
	case <-ctx.Done():
		t.Fatal("session test timed out")
	}

	return nil, nil, nil, nil
}

func TestAuthorizedSession(t *testing.T) {
	sc, cc := testConfigs(t)

	server, err := NewEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	s, c, se, ce := establishPair(t, server, client)

	if se != nil || ce != nil {
		t.Fatalf("server=%v client=%v", se, ce)
	}

	defer s.Conn.Close()
	defer c.Conn.Close()

	if s.NodeID != "node-01" || s.ID != c.ID {
		t.Fatal("session identity mismatch")
	}
}

func TestForgedNodeID(t *testing.T) {
	sc, cc := testConfigs(t)

	cc.NodeID = "forged-node"
	cc.Mappings[0].NodeID = cc.NodeID

	server, err := NewEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	s, c, se, ce := establishPair(t, server, client)

	if s != nil {
		s.Conn.Close()
	}
	if c != nil {
		c.Conn.Close()
	}

	if se == nil || ce == nil {
		t.Fatal("forged node accepted")
	}
}

func TestDisabledNode(t *testing.T) {
	sc, _ := testConfigs(t)
	sc.Nodes[0].Enabled = false

	if _, err := NewEndpoint(&sc); err == nil {
		t.Fatal("endpoint accepted empty active allowlist")
	}
}

func TestMissingCertificate(t *testing.T) {
	sc, _ := testConfigs(t)

	sc.TLS.CertFile = filepath.Join(
		t.TempDir(), "missing.pem",
	)

	if _, err := NewEndpoint(&sc); err == nil {
		t.Fatal("missing certificate accepted")
	}
}
