package multiplex

import "crypto/tls"

type SecurityStatus struct {
	Version      string
	CipherSuite  string
	ALPN         string
	PeerVerified bool
	Resumed      bool
}

func negotiatedSecurity(
	state tls.ConnectionState,
) SecurityStatus {
	if !state.HandshakeComplete {
		return SecurityStatus{}
	}

	version := tls.VersionName(state.Version)

	return SecurityStatus{
		Version:     version,
		CipherSuite: tls.CipherSuiteName(state.CipherSuite),
		ALPN:        state.NegotiatedProtocol,
		PeerVerified: len(state.VerifiedChains) > 0 &&
			len(state.PeerCertificates) > 0,
		Resumed: state.DidResume,
	}
}

func (e *Engine) SecurityStatus() SecurityStatus {
	if e == nil {
		return SecurityStatus{}
	}

	transport, ok := e.conn.(*secureTransport)

	if !ok || transport == nil || transport.Conn == nil {
		return SecurityStatus{}
	}

	return negotiatedSecurity(
		transport.Conn.ConnectionState(),
	)
}
