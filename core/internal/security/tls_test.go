package security

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"

	"netbridgepro/internal/protocol"
)

func testTLSConfigs(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()

	ca := testCA(t)

	serverID, err := ca.Issue(
		"server-test",
		RoleServer,
		[]string{"server.example.test"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	clientID, err := ca.Issue(
		"client-test",
		RoleClient,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	serverCfg, err := ServerTLSConfig(
		serverID,
		ca.CertificatePEM,
	)
	if err != nil {
		t.Fatal(err)
	}

	clientCfg, err := ClientTLSConfig(
		clientID,
		ca.CertificatePEM,
		"server.example.test",
	)
	if err != nil {
		t.Fatal(err)
	}

	return serverCfg, clientCfg
}

func TestTLSConfigPolicy(t *testing.T) {
	server, client := testTLSConfigs(t)

	for _, cfg := range []*tls.Config{server, client} {
		if cfg.MinVersion != tls.VersionTLS13 ||
			cfg.MaxVersion != tls.VersionTLS13 {
			t.Fatal("TLS 1.3 policy failed")
		}

		if cfg.InsecureSkipVerify {
			t.Fatal("certificate verification disabled")
		}

		if !cfg.SessionTicketsDisabled {
			t.Fatal("session tickets enabled")
		}

		if len(cfg.NextProtos) != 1 ||
			cfg.NextProtos[0] != ALPN {
			t.Fatal("incorrect ALPN")
		}
	}

	if server.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatal("client authentication not enforced")
	}
}

func TestSecureLoopbackFrame(t *testing.T) {
	serverCfg, clientCfg := testTLSConfigs(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		raw, err := listener.Accept()
		if err != nil {
			result <- err
			return
		}
		defer raw.Close()

		raw.SetDeadline(time.Now().Add(5 * time.Second))

		secure, err := SecureHandshake(
			ctx, raw, serverCfg, true, 3*time.Second,
		)
		if err != nil {
			result <- err
			return
		}

		frame, err := protocol.ReadFrame(secure)
		if err != nil {
			result <- err
			return
		}

		result <- protocol.WriteFrame(secure, frame)
	}()

	dialer := net.Dialer{}

	raw, err := dialer.DialContext(
		ctx,
		"tcp",
		listener.Addr().String(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	raw.SetDeadline(time.Now().Add(5 * time.Second))

	secure, err := SecureHandshake(
		ctx, raw, clientCfg, false, 3*time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}

	frame := protocol.Frame{
		Type:     protocol.TypeData,
		StreamID: 1,
		Payload:  []byte("NetBridge TLS secure test"),
	}

	if err := protocol.WriteFrame(secure, frame); err != nil {
		t.Fatal(err)
	}

	received, err := protocol.ReadFrame(secure)
	if err != nil {
		t.Fatal(err)
	}

	if received.Type != frame.Type ||
		received.StreamID != frame.StreamID ||
		!bytes.Equal(received.Payload, frame.Payload) {
		t.Fatal("encrypted frame mismatch")
	}

	state := secure.ConnectionState()

	if state.Version != tls.VersionTLS13 {
		t.Fatal("incorrect TLS version")
	}

	if state.NegotiatedProtocol != ALPN {
		t.Fatal("incorrect negotiated protocol")
	}

	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	t.Log("TLS 1.3 encrypted NBP/1 round-trip verified")
}

func TestRejectedTLSConnections(t *testing.T) {
	cases := []struct {
		name   string
		modify func(*testing.T, *tls.Config, *tls.Config)
	}{
		{
			"wrong_hostname",
			func(t *testing.T, s, c *tls.Config) {
				c.ServerName = "wrong.example.test"
			},
		},
		{
			"missing_client_certificate",
			func(t *testing.T, s, c *tls.Config) {
				c.Certificates = nil
			},
		},
		{
			"wrong_server_ca",
			func(t *testing.T, s, c *tls.Config) {
				other := testCA(t)
				roots, err := loadRoots(other.CertificatePEM)
				if err != nil {
					t.Fatal(err)
				}
				c.RootCAs = roots
			},
		},
		{
			"wrong_client_ca",
			func(t *testing.T, s, c *tls.Config) {
				other := testCA(t)
				roots, err := loadRoots(other.CertificatePEM)
				if err != nil {
					t.Fatal(err)
				}
				s.ClientCAs = roots
			},
		},
		{
			"wrong_alpn",
			func(t *testing.T, s, c *tls.Config) {
				c.NextProtos = []string{"wrong/1"}
			},
		},
		{
			"tls12_only",
			func(t *testing.T, s, c *tls.Config) {
				c.MinVersion = tls.VersionTLS12
				c.MaxVersion = tls.VersionTLS12
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			serverCfg, clientCfg := testTLSConfigs(t)
			tc.modify(t, serverCfg, clientCfg)

			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()

			ctx, cancel := context.WithTimeout(
				context.Background(),
				3*time.Second,
			)
			defer cancel()

			result := make(chan error, 1)

			go func() {
				_, err := SecureHandshake(
					ctx, a, serverCfg, true, 2*time.Second,
				)
				result <- err
			}()

			_, clientErr := SecureHandshake(
				ctx, b, clientCfg, false, 2*time.Second,
			)

			serverErr := <-result

			if serverErr == nil {
				t.Fatal("server accepted unauthorized connection")
			}

			t.Logf(
				"Rejected: server=%v client=%v",
				serverErr, clientErr,
			)
		})
	}
}

func TestHandshakeTimeout(t *testing.T) {
	serverCfg, _ := testTLSConfigs(t)

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	started := time.Now()

	_, err := SecureHandshake(
		context.Background(),
		a,
		serverCfg,
		true,
		150*time.Millisecond,
	)

	if err == nil {
		t.Fatal("stalled handshake accepted")
	}

	if time.Since(started) > 2*time.Second {
		t.Fatal("handshake timeout not enforced")
	}
}

func TestInvalidTLSInputs(t *testing.T) {
	if _, err := ServerTLSConfig(nil, nil); err == nil {
		t.Fatal("missing server identity accepted")
	}

	if _, err := ClientTLSConfig(nil, nil, ""); err == nil {
		t.Fatal("missing server name accepted")
	}

	if _, err := loadRoots([]byte("invalid")); err == nil {
		t.Fatal("invalid CA accepted")
	}

	_, clientCfg := testTLSConfigs(t)

	clientCfg.InsecureSkipVerify = true

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	if _, err := SecureHandshake(
		context.Background(),
		a,
		clientCfg,
		false,
		time.Second,
	); err == nil {
		t.Fatal("insecure TLS configuration accepted")
	}
}
