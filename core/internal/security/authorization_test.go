package security

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func testFingerprint(
	t *testing.T,
	cert *x509.Certificate,
) string {
	t.Helper()

	fp, err := CertificateFingerprint(cert)
	if err != nil {
		t.Fatal(err)
	}

	return fp
}

func testTLSFingerprint(
	t *testing.T,
	cfg *tls.Config,
) string {
	t.Helper()

	cert, err := x509.ParseCertificate(
		cfg.Certificates[0].Certificate[0],
	)
	if err != nil {
		t.Fatal(err)
	}

	return testFingerprint(t, cert)
}

func TestCertificateFingerprint(t *testing.T) {
	ca := testCA(t)

	fp := testFingerprint(t, ca.Certificate)

	if len(fp) != 64 {
		t.Fatal("incorrect fingerprint length")
	}

	fromPEM, err := FingerprintPEM(ca.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	if fromPEM != fp {
		t.Fatal("fingerprint mismatch")
	}

	if _, err := CertificateFingerprint(nil); err == nil {
		t.Fatal("nil certificate accepted")
	}

	if _, err := FingerprintPEM([]byte("invalid")); err == nil {
		t.Fatal("invalid PEM accepted")
	}
}

func TestPeerAllowlist(t *testing.T) {
	first := testCA(t)
	second := testCA(t)

	fp := testFingerprint(t, first.Certificate)

	allowlist, err := NewPeerAllowlist([]string{
		strings.ToUpper(fp),
	})
	if err != nil {
		t.Fatal(err)
	}

	if allowlist.Count() != 1 {
		t.Fatal("incorrect allowlist count")
	}

	if err := allowlist.Authorize(first.Certificate); err != nil {
		t.Fatal(err)
	}

	if !errors.Is(
		allowlist.Authorize(second.Certificate),
		ErrUnauthorizedPeer,
	) {
		t.Fatal("unauthorized certificate accepted")
	}

	if !errors.Is(
		allowlist.Authorize(nil),
		ErrUnauthorizedPeer,
	) {
		t.Fatal("nil certificate accepted")
	}
}

func TestCertificateRotation(t *testing.T) {
	first := testCA(t)
	second := testCA(t)
	third := testCA(t)

	allowlist, err := NewPeerAllowlist([]string{
		testFingerprint(t, first.Certificate),
		testFingerprint(t, second.Certificate),
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, cert := range []*x509.Certificate{
		first.Certificate,
		second.Certificate,
	} {
		if err := allowlist.Authorize(cert); err != nil {
			t.Fatal(err)
		}
	}

	if !errors.Is(
		allowlist.Authorize(third.Certificate),
		ErrUnauthorizedPeer,
	) {
		t.Fatal("unlisted certificate accepted")
	}
}

func TestInvalidAllowlist(t *testing.T) {
	valid := strings.Repeat("a", 64)

	cases := [][]string{
		nil,
		{},
		{""},
		{"abc"},
		{strings.Repeat("z", 64)},
		{valid, strings.ToUpper(valid)},
		make([]string, MaxAllowedPeers+1),
	}

	for _, values := range cases {
		if _, err := NewPeerAllowlist(values); err == nil {
			t.Fatal("invalid allowlist accepted")
		}
	}

	var missing *PeerAllowlist

	if missing.Count() != 0 {
		t.Fatal("nil allowlist count mismatch")
	}

	if !errors.Is(
		missing.Authorize(nil),
		ErrUnauthorizedPeer,
	) {
		t.Fatal("nil allowlist accepted")
	}
}

func TestAuthorizationRequiresVerifiedTLS(t *testing.T) {
	ca := testCA(t)

	allowlist, err := NewPeerAllowlist([]string{
		testFingerprint(t, ca.Certificate),
	})
	if err != nil {
		t.Fatal(err)
	}

	if !errors.Is(
		allowlist.VerifyConnection(tls.ConnectionState{}),
		ErrUnauthorizedPeer,
	) {
		t.Fatal("unverified TLS state accepted")
	}
}

func TestAuthorizationConfigClone(t *testing.T) {
	server, client := testTLSConfigs(t)

	allowlist, err := NewPeerAllowlist([]string{
		testTLSFingerprint(t, client),
	})
	if err != nil {
		t.Fatal(err)
	}

	secured, err := WithPeerAuthorization(server, allowlist)
	if err != nil {
		t.Fatal(err)
	}

	if secured == server ||
		server.VerifyConnection != nil ||
		secured.VerifyConnection == nil {
		t.Fatal("TLS config clone policy failed")
	}

	if _, err := WithPeerAuthorization(nil, allowlist); err == nil {
		t.Fatal("nil config accepted")
	}

	if _, err := WithPeerAuthorization(server, nil); err == nil {
		t.Fatal("nil allowlist accepted")
	}

	insecure := server.Clone()
	insecure.InsecureSkipVerify = true

	if _, err := WithPeerAuthorization(
		insecure, allowlist,
	); err == nil {
		t.Fatal("insecure configuration accepted")
	}
}

func TestAuthorizedTLSConnections(t *testing.T) {
	cases := []struct {
		name         string
		rejectServer bool
		rejectClient bool
	}{
		{"both_authorized", false, false},
		{"client_not_allowed", false, true},
		{"server_not_allowed", true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, client := testTLSConfigs(t)

			serverFP := testTLSFingerprint(t, server)
			clientFP := testTLSFingerprint(t, client)

			other := testCA(t)
			otherFP := testFingerprint(t, other.Certificate)

			if tc.rejectServer {
				serverFP = otherFP
			}

			if tc.rejectClient {
				clientFP = otherFP
			}

			serverList, err := NewPeerAllowlist([]string{
				clientFP,
			})
			if err != nil {
				t.Fatal(err)
			}

			clientList, err := NewPeerAllowlist([]string{
				serverFP,
			})
			if err != nil {
				t.Fatal(err)
			}

			server, err = WithPeerAuthorization(
				server, serverList,
			)
			if err != nil {
				t.Fatal(err)
			}

			client, err = WithPeerAuthorization(
				client, clientList,
			)
			if err != nil {
				t.Fatal(err)
			}

			listener, err := net.Listen(
				"tcp", "127.0.0.1:0",
			)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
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

				_, err = SecureHandshake(
					ctx, raw, server, true, 3*time.Second,
				)

				result <- err
			}()

			dialer := net.Dialer{}

			raw, err := dialer.DialContext(
				ctx, "tcp", listener.Addr().String(),
			)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()

			_, clientErr := SecureHandshake(
				ctx, raw, client, false, 3*time.Second,
			)

			var serverErr error

			select {
			case serverErr = <-result:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			if tc.rejectClient {
				if !errors.Is(
					serverErr, ErrUnauthorizedPeer,
				) {
					t.Fatalf(
						"expected client rejection, got %v",
						serverErr,
					)
				}
				return
			}

			if tc.rejectServer {
				if !errors.Is(
					clientErr, ErrUnauthorizedPeer,
				) {
					t.Fatalf(
						"expected server rejection, got %v",
						clientErr,
					)
				}
				return
			}

			if serverErr != nil || clientErr != nil {
				t.Fatalf(
					"authorized connection failed: %v / %v",
					serverErr, clientErr,
				)
			}
		})
	}
}

func TestPreviousVerificationPreserved(t *testing.T) {
	server, client := testTLSConfigs(t)

	cert, err := x509.ParseCertificate(
		client.Certificates[0].Certificate[0],
	)
	if err != nil {
		t.Fatal(err)
	}

	allowlist, err := NewPeerAllowlist([]string{
		testFingerprint(t, cert),
	})
	if err != nil {
		t.Fatal(err)
	}

	expected := errors.New("previous verification rejected")

	server.VerifyConnection = func(tls.ConnectionState) error {
		return expected
	}

	secured, err := WithPeerAuthorization(server, allowlist)
	if err != nil {
		t.Fatal(err)
	}

	state := tls.ConnectionState{
		Version:            tls.VersionTLS13,
		NegotiatedProtocol: ALPN,
		PeerCertificates:   []*x509.Certificate{cert},
		VerifiedChains:     [][]*x509.Certificate{{cert}},
	}

	if !errors.Is(
		secured.VerifyConnection(state),
		expected,
	) {
		t.Fatal("previous verification was bypassed")
	}
}
