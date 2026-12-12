package session

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"netbridgepro/internal/mvpconfig"
	"netbridgepro/internal/protocol"
	"netbridgepro/internal/security"
)

const Timeout = 10 * time.Second

type Endpoint struct {
	mux    bool
	config *tls.Config
	server bool
	nodeID string
	peers  map[string]string
	replay *security.ReplayCache
}

type Session struct {
	Conn   *tls.Conn
	NodeID string
	ID     security.SessionID
}

func NewEndpoint(c *mvpconfig.Config) (*Endpoint, error) {
	return newEndpoint(c, false)
}

// NewMuxEndpoint establishes authenticated multiplex sessions.
func NewMuxEndpoint(c *mvpconfig.Config) (*Endpoint, error) {
	return newEndpoint(c, true)
}

func newEndpoint(c *mvpconfig.Config, mux bool) (*Endpoint, error) {
	if c == nil {
		return nil, fmt.Errorf("configuration required")
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}

	ca, err := os.ReadFile(c.TLS.CAFile)
	if err != nil {
		return nil, fmt.Errorf("read CA: %w", err)
	}

	cert, err := os.ReadFile(c.TLS.CertFile)
	if err != nil {
		return nil, fmt.Errorf("read certificate: %w", err)
	}

	key, err := os.ReadFile(c.TLS.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("read private key: %w", err)
	}

	identity := &security.Identity{
		CertificatePEM: cert,
		PrivateKeyPEM:  key,
	}

	e := &Endpoint{
		mux:    mux,
		server: c.Role == "server",
		nodeID: c.NodeID,
		peers:  make(map[string]string),
	}

	var fingerprints []string
	var cfg *tls.Config

	if e.server {
		cfg, err = security.ServerTLSConfig(identity, ca)
		if err != nil {
			return nil, err
		}

		for _, node := range c.Nodes {
			if !node.Enabled {
				continue
			}

			fp := strings.ToLower(node.Fingerprint)
			fingerprints = append(fingerprints, fp)
			e.peers[fp] = node.ID
		}

		e.replay, err = security.NewReplayCache(
			16384, 5*time.Minute,
		)

		if err != nil {
			return nil, err
		}
	} else {
		cfg, err = security.ClientTLSConfig(
			identity, ca, c.TLS.ServerName,
		)

		if err != nil {
			return nil, err
		}

		fingerprints = []string{
			c.TLS.ServerFingerprint,
		}
	}

	if mux {
		cfg.NextProtos = []string{security.MuxALPN}
	}

	allowlist, err := security.NewPeerAllowlist(fingerprints)
	if err != nil {
		return nil, err
	}

	e.config, err = security.WithPeerAuthorization(
		cfg, allowlist,
	)

	if err != nil {
		return nil, err
	}

	return e, nil
}

func (e *Endpoint) Establish(
	ctx context.Context,
	raw net.Conn,
) (*Session, error) {
	if raw == nil {
		return nil, fmt.Errorf("connection required")
	}

	success := false

	defer func() {
		if !success {
			raw.Close()
		}
	}()

	if e == nil || e.config == nil || ctx == nil {
		return nil, fmt.Errorf("invalid session endpoint")
	}

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	deadline, _ := ctx.Deadline()

	if err := raw.SetDeadline(deadline); err != nil {
		return nil, err
	}

	stop := context.AfterFunc(ctx, func() {
		raw.Close()
	})
	defer stop()

	handshake := security.SecureHandshake

	if e.mux {
		handshake = security.MuxSecureHandshake
	}

	conn, err := handshake(
		ctx, raw, e.config, e.server, Timeout,
	)

	if err != nil {
		return nil, err
	}

	var s *Session

	if e.server {
		s, err = e.accept(conn)
	} else {
		s, err = e.connect(conn)
	}

	if err != nil {
		return nil, err
	}

	if !stop() {
		return nil, fmt.Errorf("session cancelled")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := raw.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}

	success = true

	return s, nil
}

func (e *Endpoint) accept(conn *tls.Conn) (*Session, error) {
	state := conn.ConnectionState()

	if len(state.PeerCertificates) == 0 {
		return nil, fmt.Errorf("missing peer certificate")
	}

	fp, err := security.CertificateFingerprint(
		state.PeerCertificates[0],
	)

	if err != nil {
		return nil, err
	}

	expected, ok := e.peers[strings.ToLower(fp)]

	if !ok {
		return nil, security.ErrUnauthorizedPeer
	}

	frame, err := protocol.ReadFrame(conn)

	if err != nil {
		return nil, err
	}

	if frame.Type != protocol.TypeHello ||
		len(frame.Payload) < 33 ||
		len(frame.Payload) > 96 {
		return nil, fmt.Errorf("invalid session hello")
	}

	var id security.SessionID
	copy(id[:], frame.Payload[:32])

	nodeID := string(frame.Payload[32:])

	if nodeID != expected {
		return nil, security.ErrUnauthorizedPeer
	}

	if err := e.replay.Accept(id); err != nil {
		return nil, err
	}

	if err := protocol.WriteFrame(conn, protocol.Frame{
		Type:    protocol.TypeAuth,
		Payload: id[:],
	}); err != nil {
		return nil, err
	}

	return &Session{
		Conn:   conn,
		NodeID: nodeID,
		ID:     id,
	}, nil
}

func (e *Endpoint) connect(conn *tls.Conn) (*Session, error) {
	id, err := security.NewSessionID()

	if err != nil {
		return nil, err
	}

	payload := append(
		append([]byte{}, id[:]...),
		[]byte(e.nodeID)...,
	)

	if err := protocol.WriteFrame(conn, protocol.Frame{
		Type:    protocol.TypeHello,
		Payload: payload,
	}); err != nil {
		return nil, err
	}

	frame, err := protocol.ReadFrame(conn)

	if err != nil {
		return nil, err
	}

	if frame.Type != protocol.TypeAuth ||
		len(frame.Payload) != len(id) ||
		string(frame.Payload) != string(id[:]) {
		return nil, fmt.Errorf("session not authorized")
	}

	return &Session{
		Conn:   conn,
		NodeID: e.nodeID,
		ID:     id,
	}, nil
}
