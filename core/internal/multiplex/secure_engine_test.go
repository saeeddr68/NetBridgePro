package multiplex

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/security"
	authsession "netbridgepro/internal/session"
)

func secureTestEndpoints(t *testing.T, target string) (
	*authsession.Endpoint, *authsession.Endpoint,
) {
	t.Helper()

	ca, err := security.NewAuthority("MUX Engine Test CA")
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

	sc := mvpconfig.Config{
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
				Name:     "tcp-main",
				NodeID:   "node-01",
				Protocol: "tcp",
				Listen:   ":20001",
				Target:   target,
			},
		},
	}

	cc := mvpconfig.Config{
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
				Name:     "tcp-main",
				NodeID:   "node-01",
				Protocol: "tcp",
				Target:   target,
			},
		},
	}

	se, err := authsession.NewMuxEndpoint(&sc)
	if err != nil {
		t.Fatal(err)
	}

	ce, err := authsession.NewMuxEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	return se, ce
}

func TestSecureEngineData(t *testing.T) {
	lifetime, stop := context.WithTimeout(
		context.Background(), 20*time.Second,
	)
	defer stop()

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	targetAddr := target.Addr().String()

	server, client := secureTestEndpoints(t, targetAddr)

	echoDone := make(chan error, 1)

	go func() {
		conn, err := target.Accept()
		if err != nil {
			echoDone <- err
			return
		}
		defer conn.Close()

		conn.SetDeadline(time.Now().Add(10 * time.Second))

		_, err = io.Copy(conn, conn)
		echoDone <- err
	}()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	attempt, cancelAttempt := context.WithTimeout(
		lifetime, 5*time.Second,
	)
	defer cancelAttempt()

	type result struct {
		engine *SecureEngine
		err    error
	}

	results := make(chan result, 1)

	go func() {
		raw, err := listener.Accept()
		if err != nil {
			results <- result{nil, err}
			return
		}

		engine, err := EstablishSecureEngine(
			lifetime, attempt, server, raw,
			MaxStreamsPerSession, nil,
		)

		results <- result{engine, err}
	}()

	dialer := net.Dialer{}

	raw, err := dialer.DialContext(
		attempt, "tcp", listener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	foreign, err := EstablishSecureEngine(
		lifetime, attempt, client, raw,
		MaxStreamsPerSession,
		map[string]string{
			"tcp-main": targetAddr,
		},
	)

	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()

	var iran *SecureEngine

	select {
	case r := <-results:
		if r.err != nil {
			t.Fatal(r.err)
		}
		iran = r.engine
	case <-attempt.Done():
		t.Fatal("secure engine establishment timed out")
	}

	defer iran.Close()

	if iran.NodeID() != "node-01" ||
		foreign.NodeID() != "node-01" ||
		iran.SessionID() != foreign.SessionID() {
		t.Fatal("authenticated identity mismatch")
	}

	t.Log("Authenticated secure engines established")

	cancelAttempt()

	if lifetime.Err() != nil {
		t.Fatal("attempt cancellation affected lifetime")
	}

	t.Log("Authentication context cancelled")

	foreignRelay := make(chan error, 1)

	go func() {
		accepted, err := foreign.Accept(lifetime)
		if err != nil {
			foreignRelay <- err
			return
		}

		foreignRelay <- foreign.Relay(
			accepted.Stream, accepted.Conn,
		)
	}()

	stream, err := iran.Open(lifetime, "tcp-main")
	if err != nil {
		t.Fatal(err)
	}

	localListener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer localListener.Close()

	user, err := dialer.DialContext(
		lifetime, "tcp",
		localListener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer user.Close()

	local, err := localListener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()

	iranRelay := make(chan error, 1)

	go func() {
		iranRelay <- iran.Relay(stream, local)
	}()

	user.SetDeadline(time.Now().Add(10 * time.Second))

	payload := make([]byte, 1024*1024)

	for i := range payload {
		payload[i] = byte(i % 251)
	}

	received := make([]byte, len(payload))
	writeDone := make(chan error, 1)

	go func() {
		_, err := io.Copy(
			user, bytes.NewReader(payload),
		)
		writeDone <- err
	}()

	if _, err := io.ReadFull(user, received); err != nil {
		t.Fatal(err)
	}

	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(payload, received) {
		t.Fatal("encrypted MUX payload mismatch")
	}

	t.Logf(
		"Exact encrypted bidirectional transfer: %d bytes",
		len(payload)*2,
	)

	if err := user.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}

	var b [1]byte

	if n, err := user.Read(b[:]); n != 0 || err != io.EOF {
		t.Fatalf("half-close failed: n=%d err=%v", n, err)
	}

	for _, done := range []<-chan error{
		iranRelay, foreignRelay, echoDone,
	} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-lifetime.Done():
			t.Fatal("relay shutdown timed out")
		}
	}

	if iran.Count() != 0 || foreign.Count() != 0 {
		t.Fatal("stream resources not released")
	}

	t.Log("TCP half-close and stream cleanup verified")

	stop()

	for _, engine := range []*SecureEngine{
		iran, foreign,
	} {
		select {
		case <-engine.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("secure engine shutdown timed out")
		}
	}

	t.Log("Lifetime cancellation terminated both engines")
}
