package server

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/protocol"
	"netbridgepro/internal/security"
	"netbridgepro/internal/session"
)

func testConfigs(t *testing.T) (
	mvpconfig.Config, mvpconfig.Config,
) {
	t.Helper()

	ca, err := security.NewAuthority("Runtime Test CA")
	if err != nil {
		t.Fatal(err)
	}

	sid, err := ca.Issue(
		"server",
		security.RoleServer,
		[]string{"server.example.test"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	cid, err := ca.Issue(
		"client", security.RoleClient, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	sfp, err := security.FingerprintPEM(sid.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	cfp, err := security.FingerprintPEM(cid.CertificatePEM)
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
		Listen:    "127.0.0.1:8443",
		TLS: mvpconfig.TLSConfig{
			CAFile:   caFile,
			CertFile: write("server.pem", sid.CertificatePEM),
			KeyFile:  write("server.key", sid.PrivateKeyPEM),
		},
		Nodes: []mvpconfig.Node{
			{
				ID:          "node-01",
				Enabled:     true,
				Fingerprint: cfp,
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

	cc := mvpconfig.Config{
		Role:      "client",
		Transport: "tcp-tls",
		Remote:    "127.0.0.1:8443",
		NodeID:    "node-01",
		TLS: mvpconfig.TLSConfig{
			CAFile:            caFile,
			CertFile:          write("client.pem", cid.CertificatePEM),
			KeyFile:           write("client.key", cid.PrivateKeyPEM),
			ServerName:        "server.example.test",
			ServerFingerprint: sfp,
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

	return sc, cc
}

func waitCounts(t *testing.T, s *Server, want int) {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)

	for time.Now().Before(deadline) {
		_, count := s.Counts()

		if count == want {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	_, count := s.Counts()
	t.Fatalf("sessions=%d want=%d", count, want)
}

func TestServerRuntime(t *testing.T) {
	sc, cc := testConfigs(t)

	s, err := New(&sc)
	if err != nil {
		t.Fatal(err)
	}

	endpoint, err := session.NewEndpoint(&cc)
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- s.Serve(ctx, listener)
	}()

	connect := func() *session.Session {
		raw, err := net.DialTimeout(
			"tcp", listener.Addr().String(), time.Second,
		)

		if err != nil {
			t.Fatal(err)
		}

		authenticated, err := endpoint.Establish(ctx, raw)

		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			authenticated.Conn.NetConn().Close()
		})

		if err := authenticated.Conn.SetDeadline(
			time.Now().Add(5 * time.Second),
		); err != nil {
			t.Fatal(err)
		}

		return authenticated
	}

	a := connect()
	b := connect()

	waitCounts(t, s, 2)

	payload := []byte("netbridge-ping")

	if err := protocol.WriteFrame(
		a.Conn,
		protocol.Frame{
			Type:    protocol.TypePing,
			Payload: payload,
		},
	); err != nil {
		t.Fatal(err)
	}

	pong, err := protocol.ReadFrame(a.Conn)

	if err != nil {
		t.Fatal(err)
	}

	if pong.Type != protocol.TypePong ||
		!bytes.Equal(pong.Payload, payload) {
		t.Fatal("incorrect pong")
	}

	snapshot := s.Snapshot()

	if len(snapshot) != 1 ||
		snapshot[0].NodeID != "node-01" ||
		snapshot[0].Sessions != 2 {
		t.Fatal("incorrect registry state")
	}

	a.Conn.NetConn().Close()

	waitCounts(t, s, 1)

	if err := protocol.WriteFrame(
		b.Conn,
		protocol.Frame{
			Type: protocol.TypeGoAway,
		},
	); err != nil {
		t.Fatal(err)
	}

	waitCounts(t, s, 0)

	c := connect()

	waitCounts(t, s, 1)

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server shutdown timed out")
	}

	waitCounts(t, s, 0)

	if _, err := c.Conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("session remained open")
	}
}

func TestInvalidServer(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("nil configuration accepted")
	}

	if _, err := New(&mvpconfig.Config{
		Role: "client",
	}); err == nil {
		t.Fatal("client configuration accepted")
	}
}

func TestInvalidControlFrame(t *testing.T) {
	for _, frame := range []protocol.Frame{
		{
			Type:     protocol.TypeData,
			StreamID: 1,
			Payload:  []byte("unexpected data"),
		},
		{
			Type:    protocol.TypePing,
			Payload: make([]byte, 33),
		},
	} {
		a, b := net.Pipe()

		func() {
			defer a.Close()
			defer b.Close()

			ctx, cancel := context.WithCancel(
				context.Background(),
			)
			defer cancel()

			managed, err := security.NewManagedConnection(
				ctx,
				a,
				security.DefaultConnectionOptions(),
			)

			if err != nil {
				t.Fatal(err)
			}

			defer managed.Close()

			done := make(chan struct{})

			go func() {
				defer close(done)
				serveControl(managed)
			}()

			b.SetDeadline(time.Now().Add(2 * time.Second))

			if err := protocol.WriteFrame(b, frame); err != nil {
				t.Fatal(err)
			}

			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("invalid frame not rejected")
			}
		}()
	}
}
