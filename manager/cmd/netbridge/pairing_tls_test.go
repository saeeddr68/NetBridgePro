package main

import (
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"
)

func pairingTLSFixture(t *testing.T) (
	pairingKey,
	*pairingAuthority,
	pairingIdentity,
	*pairingAuthorization,
	*tls.Config,
) {
	t.Helper()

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

	t.Cleanup(func() { clear(server.key) })

	fp, err := pairingFingerprint(server.cert)
	if err != nil {
		t.Fatal(err)
	}

	p, err := newPairingKey(
		"192.0.2.10", 7070, 8443, fp, now,
	)
	if err != nil {
		t.Fatal(err)
	}

	auth, err := newPairingAuthorization(p, now)
	if err != nil {
		t.Fatal(err)
	}

	config, err := pairingServerTLS(server)
	if err != nil {
		t.Fatal(err)
	}

	return p, ca, server, auth, config
}

func TestPairingTLSExchange(t *testing.T) {
	p, ca, server, auth, config :=
		pairingTLSFixture(t)

	a, b := net.Pipe()
	done := make(chan error, 1)

	go func() {
		_, err := pairingHandleEnrollment(
			a, config, auth, ca, server,
		)
		done <- err
	}()

	response, private, err := pairingExchange(b, p)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if _, err := tls.X509KeyPair(
		response.Certificate, private,
	); err != nil {
		t.Fatal(err)
	}

	if err := auth.consume(
		p.Token, time.Now(),
	); err == nil {
		t.Fatal("enrollment token remained usable")
	}
}

func TestPairingTLSWrongFingerprint(t *testing.T) {
	p, ca, server, auth, config :=
		pairingTLSFixture(t)

	p.Fingerprint = strings.Repeat("0", 64)

	a, b := net.Pipe()
	done := make(chan error, 1)

	go func() {
		_, err := pairingHandleEnrollment(
			a, config, auth, ca, server,
		)
		done <- err
	}()

	_, _, err := pairingExchange(b, p)

	if err == nil {
		t.Fatal("wrong server fingerprint accepted")
	}

	<-done

	if err := auth.consume(
		p.Token, time.Now(),
	); err != nil {
		t.Fatal("token consumed before server authentication")
	}
}

func TestPairingTLSWrongToken(t *testing.T) {
	p, ca, server, auth, config :=
		pairingTLSFixture(t)

	original := p.Token

	other, err := newPairingKey(
		p.IP, p.TunnelPort, p.ConfigPort,
		p.Fingerprint, time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}

	p.Token = other.Token

	a, b := net.Pipe()
	done := make(chan error, 1)

	go func() {
		_, err := pairingHandleEnrollment(
			a, config, auth, ca, server,
		)
		done <- err
	}()

	_, _, err = pairingExchange(b, p)

	if err == nil {
		t.Fatal("wrong token accepted")
	}

	if err := <-done; err == nil {
		t.Fatal("server accepted wrong token")
	}

	if err := auth.consume(
		original, time.Now(),
	); err != nil {
		t.Fatal("valid token was incorrectly consumed")
	}
}
