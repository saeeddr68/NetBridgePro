package main

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"
)

func TestPairingPKI(t *testing.T) {
	now := time.Now()

	ca, err := newPairingAuthority(now)
	if err != nil {
		t.Fatal(err)
	}

	server, err := ca.serverIdentity(
		net.ParseIP("192.0.2.10"), now,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(server.key)

	csr, private, err := newPairingCSR()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)

	client, err := ca.signCSR(csr, now)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := tls.X509KeyPair(
		server.cert, server.key,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := tls.X509KeyPair(
		client, private,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := tls.X509KeyPair(
		client, server.key,
	); err == nil {
		t.Fatal("wrong private key accepted")
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)

	sc, err := parseSingleCertificate(server.cert)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := sc.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		DNSName:     "192.0.2.10",
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
	}); err != nil {
		t.Fatal(err)
	}

	cc, err := parseSingleCertificate(client)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := cc.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := cc.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
	}); err == nil {
		t.Fatal("client accepted as server")
	}

	sfp, err := pairingFingerprint(server.cert)
	if err != nil {
		t.Fatal(err)
	}

	cfp, err := pairingFingerprint(client)
	if err != nil {
		t.Fatal(err)
	}

	if len(sfp) != 64 || len(cfp) != 64 ||
		sfp == cfp {
		t.Fatal("invalid fingerprints")
	}
}

func TestPairingPKIRejectCSR(t *testing.T) {
	now := time.Now()

	ca, err := newPairingAuthority(now)
	if err != nil {
		t.Fatal(err)
	}

	csr, key, err := newPairingCSR()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)

	csr[len(csr)-1] ^= 1

	for _, bad := range [][]byte{
		nil,
		[]byte("invalid"),
		make([]byte, 16385),
		csr,
	} {
		if _, err := ca.signCSR(bad, now); err == nil {
			t.Fatal("invalid CSR accepted")
		}
	}
}

func TestPairingPKIExpiredAuthority(t *testing.T) {
	now := time.Now()

	ca, err := newPairingAuthority(now)
	if err != nil {
		t.Fatal(err)
	}

	csr, key, err := newPairingCSR()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)

	if _, err := ca.signCSR(
		csr, now.Add(6*365*24*time.Hour),
	); err == nil {
		t.Fatal("expired authority accepted")
	}
}
