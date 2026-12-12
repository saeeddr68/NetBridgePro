package security

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"
)

func TestMuxHandshakeCompatibility(t *testing.T) {
	ca, err := NewAuthority("MUX Test CA")
	if err != nil {
		t.Fatal(err)
	}

	serverID, err := ca.Issue(
		"iran-test",
		RoleServer,
		[]string{"netbridge.test"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	clientID, err := ca.Issue(
		"foreign-test",
		RoleClient,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	rogueCA, err := NewAuthority("Untrusted Test CA")
	if err != nil {
		t.Fatal(err)
	}

	rogueID, err := rogueCA.Issue(
		"rogue-test",
		RoleClient,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	muxServer, err := MuxServerTLSConfig(
		serverID, ca.CertificatePEM,
	)
	if err != nil {
		t.Fatal(err)
	}

	muxClient, err := MuxClientTLSConfig(
		clientID, ca.CertificatePEM, "netbridge.test",
	)
	if err != nil {
		t.Fatal(err)
	}

	legacyServer, err := ServerTLSConfig(
		serverID, ca.CertificatePEM,
	)
	if err != nil {
		t.Fatal(err)
	}

	legacyClient, err := ClientTLSConfig(
		clientID, ca.CertificatePEM, "netbridge.test",
	)
	if err != nil {
		t.Fatal(err)
	}

	noCertificate := muxClient.Clone()
	noCertificate.Certificates = nil

	wrongHostname := muxClient.Clone()
	wrongHostname.ServerName = "wrong.test"

	rogueClient, err := MuxClientTLSConfig(
		rogueID, ca.CertificatePEM, "netbridge.test",
	)
	if err != nil {
		t.Fatal(err)
	}

	noALPN := muxClient.Clone()
	noALPN.NextProtos = nil

	cases := []struct {
		name      string
		server    *tls.Config
		client    *tls.Config
		serverMux bool
		clientMux bool
		success   bool
	}{
		{"mux-to-mux", muxServer, muxClient,
			true, true, true},
		{"legacy-to-legacy", legacyServer, legacyClient,
			false, false, true},
		{"legacy-to-mux", muxServer, legacyClient,
			true, false, false},
		{"mux-to-legacy", legacyServer, muxClient,
			false, true, false},
		{"missing-client-cert", muxServer, noCertificate,
			true, true, false},
		{"wrong-hostname", muxServer, wrongHostname,
			true, true, false},
		{"untrusted-client", muxServer, rogueClient,
			true, true, false},
		{"missing-alpn", muxServer, noALPN,
			true, false, false},
	}

	type result struct {
		conn *tls.Conn
		err  error
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			defer cancel()

			listener, err := net.Listen(
				"tcp", "127.0.0.1:0",
			)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			serverResult := make(chan result, 1)

			go func() {
				raw, err := listener.Accept()
				if err != nil {
					serverResult <- result{nil, err}
					return
				}

				handshake := SecureHandshake
				if tc.serverMux {
					handshake = MuxSecureHandshake
				}

				secure, err := handshake(
					ctx, raw, tc.server.Clone(),
					true, 3*time.Second,
				)

				serverResult <- result{secure, err}
			}()

			dialer := net.Dialer{}

			raw, err := dialer.DialContext(
				ctx, "tcp", listener.Addr().String(),
			)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()

			handshake := SecureHandshake
			if tc.clientMux {
				handshake = MuxSecureHandshake
			}

			client, clientErr := handshake(
				ctx, raw, tc.client.Clone(),
				false, 3*time.Second,
			)

			var server result

			select {
			case server = <-serverResult:
			case <-ctx.Done():
				t.Fatal("server handshake timed out")
			}

			if client != nil {
				defer client.Close()
			}

			if server.conn != nil {
				defer server.conn.Close()
			}

			if !tc.success {
				if clientErr == nil && server.err == nil {
					t.Fatal("incompatible connection accepted")
				}

				t.Log("Connection rejected as expected")
				return
			}

			if clientErr != nil || server.err != nil {
				t.Fatalf(
					"handshake failed: client=%v server=%v",
					clientErr, server.err,
				)
			}

			expected := ALPN
			if tc.serverMux {
				expected = MuxALPN
			}

			for _, conn := range []*tls.Conn{
				client, server.conn,
			} {
				state := conn.ConnectionState()

				if state.Version != tls.VersionTLS13 ||
					state.NegotiatedProtocol != expected ||
					state.DidResume ||
					len(state.VerifiedChains) == 0 ||
					len(state.PeerCertificates) == 0 {
					t.Fatal("TLS security policy mismatch")
				}

				if err := conn.SetDeadline(
					time.Now().Add(2 * time.Second),
				); err != nil {
					t.Fatal(err)
				}
			}

			payload := bytes.Repeat(
				[]byte("NetBridge TLS test"),
				4096,
			)

			received := make([]byte, len(payload))

			if n, err := client.Write(payload); err != nil || n != len(payload) {
				t.Fatalf("TLS write: n=%d err=%v", n, err)
			}

			if _, err := io.ReadFull(
				server.conn, received,
			); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(payload, received) {
				t.Fatal("TLS payload mismatch")
			}

			if n, err := server.conn.Write(received); err != nil || n != len(received) {
				t.Fatalf("TLS reply: n=%d err=%v", n, err)
			}

			if _, err := io.ReadFull(
				client, received,
			); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(payload, received) {
				t.Fatal("TLS reply mismatch")
			}

			t.Logf("TLS 1.3 and mTLS verified: %s", expected)
			t.Logf("Exact bidirectional payload: %d bytes",
				len(payload)*2)
		})
	}
}
