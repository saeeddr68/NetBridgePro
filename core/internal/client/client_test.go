package client

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/protocol"
	"netbridgepro/internal/security"
	"netbridgepro/internal/server"
)

func testConfigs(t *testing.T) (
	mvpconfig.Config, mvpconfig.Config,
) {
	t.Helper()

	ca, err := security.NewAuthority("Client Runtime Test CA")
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
		"client",
		security.RoleClient,
		nil,
		nil,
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

func TestBackoff(t *testing.T) {
	current := MinBackoff

	for i := 0; i < 100; i++ {
		current = nextBackoff(current)

		if current > MaxBackoff {
			t.Fatal("backoff exceeded maximum")
		}
	}

	if current != MaxBackoff {
		t.Fatal("incorrect maximum")
	}

	if nextBackoff(0) != MinBackoff {
		t.Fatal("incorrect minimum")
	}
}

func TestJitter(t *testing.T) {
	for i := 0; i < 1000; i++ {
		delay := jitter(10 * time.Second)

		if delay < 5*time.Second ||
			delay > 10*time.Second {
			t.Fatal("jitter out of bounds")
		}
	}

	if jitter(0) != 0 {
		t.Fatal("invalid zero jitter")
	}
}

func TestHeartbeat(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	go func() {
		frame, err := protocol.ReadFrame(b)
		if err != nil {
			return
		}

		protocol.WriteFrame(
			b,
			protocol.Frame{
				Type:    protocol.TypePong,
				Payload: frame.Payload,
			},
		)
	}()

	if err := heartbeat(a, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidHeartbeat(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	go func() {
		if _, err := protocol.ReadFrame(b); err != nil {
			return
		}

		protocol.WriteFrame(
			b,
			protocol.Frame{
				Type:    protocol.TypePong,
				Payload: []byte("wrong"),
			},
		)
	}()

	if err := heartbeat(a, time.Second); err == nil {
		t.Fatal("invalid heartbeat accepted")
	}
}

func TestHeartbeatTimeout(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	go func() {
		protocol.ReadFrame(b)
	}()

	if err := heartbeat(
		a, 50*time.Millisecond,
	); err == nil {
		t.Fatal("heartbeat timeout not enforced")
	}
}

func TestClientRuntime(t *testing.T) {
	sc, cc := testConfigs(t)

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	cc.Remote = listener.Addr().String()

	s, err := server.New(&sc)
	if err != nil {
		t.Fatal(err)
	}

	c, err := New(&cc)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	serverDone := make(chan error, 1)
	clientDone := make(chan error, 1)

	go func() {
		serverDone <- s.Serve(ctx, listener)
	}()

	go func() {
		clientDone <- c.Run(ctx)
	}()

	deadline := time.Now().Add(5 * time.Second)

	for {
		_, sessions := s.Counts()

		if c.Status().Connected && sessions == 1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("client failed to connect")
		}

		time.Sleep(10 * time.Millisecond)
	}

	if c.Status().Established != 1 {
		t.Fatal("incorrect established count")
	}

	if err := c.Run(ctx); err == nil {
		t.Fatal("duplicate runtime accepted")
	}

	cancel()

	for _, done := range []chan error{
		clientDone, serverDone,
	} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown timed out")
		}
	}

	if c.Status().Connected {
		t.Fatal("client remained connected")
	}

	if _, sessions := s.Counts(); sessions != 0 {
		t.Fatal("server retained disconnected session")
	}
}

func TestReconnectAttempts(t *testing.T) {
	_, cc := testConfigs(t)

	listener, err := net.Listen(
		"tcp", "127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	cc.Remote = listener.Addr().String()

	c, err := New(&cc)
	if err != nil {
		t.Fatal(err)
	}

	// Reject connections immediately.
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		2500*time.Millisecond,
	)
	defer cancel()

	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}

	status := c.Status()

	if status.Attempts < 2 {
		t.Fatal("reconnection not attempted")
	}

	if status.Connected || status.Established != 0 {
		t.Fatal("invalid connection state")
	}
}

func TestInvalidClient(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("nil configuration accepted")
	}

	if _, err := New(&mvpconfig.Config{
		Role: "server",
	}); err == nil {
		t.Fatal("server configuration accepted")
	}
}

func TestCancelledWait(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	if wait(ctx, time.Hour) {
		t.Fatal("cancelled wait succeeded")
	}
}
