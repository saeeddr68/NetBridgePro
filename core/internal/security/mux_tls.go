package security

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"time"
)

const MuxALPN = "netbridge-mux/1"

func MuxServerTLSConfig(
	identity *Identity,
	caPEM []byte,
) (*tls.Config, error) {
	cfg, err := ServerTLSConfig(identity, caPEM)
	if err != nil {
		return nil, err
	}

	cfg.NextProtos = []string{MuxALPN}

	return cfg, nil
}

func MuxClientTLSConfig(
	identity *Identity,
	caPEM []byte,
	serverName string,
) (*tls.Config, error) {
	cfg, err := ClientTLSConfig(
		identity, caPEM, serverName,
	)

	if err != nil {
		return nil, err
	}

	cfg.NextProtos = []string{MuxALPN}

	return cfg, nil
}

func MuxSecureHandshake(
	ctx context.Context,
	conn net.Conn,
	cfg *tls.Config,
	server bool,
	timeout time.Duration,
) (*tls.Conn, error) {
	if cfg == nil ||
		len(cfg.NextProtos) != 1 ||
		cfg.NextProtos[0] != MuxALPN ||
		!cfg.SessionTicketsDisabled ||
		cfg.ClientSessionCache != nil ||
		cfg.GetConfigForClient != nil {

		if conn != nil {
			conn.Close()
		}

		return nil, fmt.Errorf(
			"invalid multiplex TLS configuration",
		)
	}

	return secureHandshakeProtocol(
		ctx, conn, cfg, server, timeout, MuxALPN,
	)
}
