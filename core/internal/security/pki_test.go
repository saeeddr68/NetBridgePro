package security

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"
)

func testCA(t *testing.T) *Authority {
	t.Helper()

	ca, err := NewAuthority("NetBridge Test CA")
	if err != nil {
		t.Fatal(err)
	}

	return ca
}

func TestAuthority(t *testing.T) {
	ca := testCA(t)

	if !ca.Certificate.IsCA {
		t.Fatal("certificate is not a CA")
	}

	if !ca.Certificate.MaxPathLenZero {
		t.Fatal("subordinate CA is not restricted")
	}

	if err := ca.Certificate.CheckSignatureFrom(
		ca.Certificate,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := ParseCertificate(
		ca.CertificatePEM,
	); err != nil {
		t.Fatal(err)
	}
}

func TestServerIdentity(t *testing.T) {
	ca := testCA(t)

	id, err := ca.Issue(
		"server-test",
		RoleServer,
		[]string{"server.example.test"},
		[]net.IP{
			net.ParseIP("192.0.2.10"),
			net.ParseIP("2001:db8::10"),
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := tls.X509KeyPair(
		id.CertificatePEM,
		id.PrivateKeyPEM,
	); err != nil {
		t.Fatal(err)
	}

	cert, err := ParseCertificate(id.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca.Certificate)

	for _, host := range []string{
		"server.example.test",
		"192.0.2.10",
		"2001:db8::10",
	} {
		_, err := cert.Verify(x509.VerifyOptions{
			Roots:   roots,
			DNSName: host,
			KeyUsages: []x509.ExtKeyUsage{
				x509.ExtKeyUsageServerAuth,
			},
		})

		if err != nil {
			t.Fatal(err)
		}
	}

	if err := cert.VerifyHostname(
		"wrong.example.test",
	); err == nil {
		t.Fatal("wrong hostname accepted")
	}

	if cert.IsCA {
		t.Fatal("node certificate must not be a CA")
	}
}

func TestClientIdentity(t *testing.T) {
	ca := testCA(t)

	id, err := ca.Issue(
		"client-test",
		RoleClient,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	cert, err := ParseCertificate(id.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca.Certificate)

	_, err = cert.Verify(x509.VerifyOptions{
		Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = cert.Verify(x509.VerifyOptions{
		Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
	})
	if err == nil {
		t.Fatal("client accepted as server")
	}
}

func TestUntrustedAuthority(t *testing.T) {
	ca := testCA(t)
	other := testCA(t)

	id, err := ca.Issue(
		"client",
		RoleClient,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	cert, err := ParseCertificate(id.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(other.Certificate)

	_, err = cert.Verify(x509.VerifyOptions{
		Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},
	})
	if err == nil {
		t.Fatal("untrusted CA accepted")
	}
}

func TestExpiredIdentity(t *testing.T) {
	ca := testCA(t)

	id, err := ca.Issue(
		"client",
		RoleClient,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	cert, err := ParseCertificate(id.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca.Certificate)

	_, err = cert.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: cert.NotAfter.Add(time.Hour),
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},
	})
	if err == nil {
		t.Fatal("expired certificate accepted")
	}
}

func TestUniqueKeysAndSerials(t *testing.T) {
	ca := testCA(t)

	first, err := ca.Issue(
		"node-one", RoleClient, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	second, err := ca.Issue(
		"node-two", RoleClient, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	a, err := ParseCertificate(first.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	b, err := ParseCertificate(second.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}

	if a.SerialNumber.Cmp(b.SerialNumber) == 0 {
		t.Fatal("duplicate serial")
	}

	if string(first.PrivateKeyPEM) ==
		string(second.PrivateKeyPEM) {
		t.Fatal("duplicate private key")
	}
}

func TestInvalidInputs(t *testing.T) {
	ca := testCA(t)

	if _, err := NewAuthority(""); err == nil {
		t.Fatal("empty CA name accepted")
	}

	if _, err := ca.Issue(
		"", RoleClient, nil, nil,
	); err == nil {
		t.Fatal("empty node name accepted")
	}

	if _, err := ca.Issue(
		"node", Role("unknown"), nil, nil,
	); err == nil {
		t.Fatal("invalid role accepted")
	}

	if _, err := ca.Issue(
		"server", RoleServer, nil, nil,
	); err == nil {
		t.Fatal("server without SAN accepted")
	}

	if _, err := ca.Issue(
		"server",
		RoleServer,
		[]string{"*.example.test"},
		nil,
	); err == nil {
		t.Fatal("wildcard SAN accepted")
	}

	if _, err := ca.Issue(
		"server",
		RoleServer,
		nil,
		[]net.IP{net.IP{1, 2}},
	); err == nil {
		t.Fatal("invalid IP accepted")
	}

	if _, err := ParseCertificate(
		[]byte("invalid"),
	); err == nil {
		t.Fatal("invalid PEM accepted")
	}

	var missing *Authority

	if _, err := missing.Issue(
		"node", RoleClient, nil, nil,
	); err == nil {
		t.Fatal("invalid authority accepted")
	}
}
