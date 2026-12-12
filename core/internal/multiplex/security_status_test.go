package multiplex

import (
	"crypto/tls"
	"crypto/x509"
	"testing"
)

func TestFinalNegotiatedSecurity(t *testing.T) {
	cert := &x509.Certificate{}

	state := tls.ConnectionState{
		HandshakeComplete:  true,
		Version:            tls.VersionTLS13,
		CipherSuite:        tls.TLS_AES_128_GCM_SHA256,
		NegotiatedProtocol: "netbridge-mux/1",
		PeerCertificates:   []*x509.Certificate{cert},
		VerifiedChains:     [][]*x509.Certificate{{cert}},
	}

	s := negotiatedSecurity(state)

	if s.Version != "TLS 1.3" ||
		s.CipherSuite != "TLS_AES_128_GCM_SHA256" ||
		s.ALPN != "netbridge-mux/1" ||
		!s.PeerVerified ||
		s.Resumed {
		t.Fatalf("unexpected security status: %+v", s)
	}

	state.VerifiedChains = nil

	if negotiatedSecurity(state).PeerVerified {
		t.Fatal("unverified peer reported as verified")
	}

	state.HandshakeComplete = false

	if negotiatedSecurity(state) != (SecurityStatus{}) {
		t.Fatal("incomplete handshake reported")
	}

	var engine *Engine

	if engine.SecurityStatus() != (SecurityStatus{}) {
		t.Fatal("nil engine reported security")
	}
}
