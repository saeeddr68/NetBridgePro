package security

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	ALPN                    = "netbridge/1"
	DefaultHandshakeTimeout = 10 * time.Second
)

func loadIdentity(id *Identity) (tls.Certificate, error) {
	if id == nil {
		return tls.Certificate{}, fmt.Errorf("identity required")
	}

	return tls.X509KeyPair(
		id.CertificatePEM,
		id.PrivateKeyPEM,
	)
}

func loadRoots(caPEM []byte) (*x509.CertPool, error) {
	cert, err := ParseCertificate(caPEM)
	if err != nil {
		return nil, err
	}

	if !cert.IsCA || !cert.BasicConstraintsValid {
		return nil, fmt.Errorf("invalid root CA")
	}

	if cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, fmt.Errorf("CA cannot sign certificates")
	}

	roots := x509.NewCertPool()
	roots.AddCert(cert)

	return roots, nil
}

func ServerTLSConfig(
	identity *Identity,
	caPEM []byte,
) (*tls.Config, error) {

	cert, err := loadIdentity(identity)
	if err != nil {
		return nil, err
	}

	roots, err := loadRoots(caPEM)
	if err != nil {
		return nil, err
	}

	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{cert},
		ClientCAs:              roots,
		ClientAuth:             tls.RequireAndVerifyClientCert,
		SessionTicketsDisabled: true,
		NextProtos:             []string{ALPN},
	}, nil
}

func ClientTLSConfig(
	identity *Identity,
	caPEM []byte,
	serverName string,
) (*tls.Config, error) {

	if strings.TrimSpace(serverName) == "" ||
		strings.TrimSpace(serverName) != serverName {
		return nil, fmt.Errorf("valid server name required")
	}

	cert, err := loadIdentity(identity)
	if err != nil {
		return nil, err
	}

	roots, err := loadRoots(caPEM)
	if err != nil {
		return nil, err
	}

	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{cert},
		RootCAs:                roots,
		ServerName:             serverName,
		SessionTicketsDisabled: true,
		NextProtos:             []string{ALPN},
	}, nil
}

func SecureHandshake(
	ctx context.Context,
	conn net.Conn,
	cfg *tls.Config,
	server bool,
	timeout time.Duration,
) (*tls.Conn, error) {
	return secureHandshakeProtocol(
		ctx, conn, cfg, server, timeout, ALPN,
	)
}

func secureHandshakeProtocol(
	ctx context.Context,
	conn net.Conn,
	cfg *tls.Config,
	server bool,
	timeout time.Duration,
	expectedALPN string,
) (*tls.Conn, error) {

	if conn == nil {
		return nil, fmt.Errorf("connection required")
	}

	if ctx == nil || cfg == nil || timeout <= 0 {
		conn.Close()
		return nil, fmt.Errorf("invalid handshake parameters")
	}

	if cfg.InsecureSkipVerify ||
		cfg.MinVersion != tls.VersionTLS13 ||
		cfg.MaxVersion != tls.VersionTLS13 {
		conn.Close()
		return nil, fmt.Errorf("insecure TLS configuration")
	}

	if server {
		if cfg.ClientAuth != tls.RequireAndVerifyClientCert ||
			cfg.ClientCAs == nil {
			conn.Close()
			return nil, fmt.Errorf("client verification required")
		}
	} else {
		if cfg.RootCAs == nil || cfg.ServerName == "" {
			conn.Close()
			return nil, fmt.Errorf("server verification required")
		}
	}

	handshakeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var secure *tls.Conn

	if server {
		secure = tls.Server(conn, cfg)
	} else {
		secure = tls.Client(conn, cfg)
	}

	if err := secure.HandshakeContext(handshakeCtx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("TLS handshake: %w", err)
	}

	state := secure.ConnectionState()

	if state.Version != tls.VersionTLS13 ||
		state.NegotiatedProtocol != expectedALPN ||
		len(state.VerifiedChains) == 0 ||
		len(state.PeerCertificates) == 0 ||
		state.DidResume {
		conn.Close()
		return nil, fmt.Errorf("TLS security policy rejected connection")
	}

	return secure, nil
}
