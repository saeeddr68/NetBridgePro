package multiplex

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"

	"netbridgepro/internal/security"
	authsession "netbridgepro/internal/session"
)

// SecureEngine binds a multiplex engine to an authenticated identity.
type SecureEngine struct {
	*Engine

	nodeID    string
	sessionID security.SessionID
}

func (e *SecureEngine) NodeID() string {
	return e.nodeID
}

func (e *SecureEngine) SessionID() security.SessionID {
	return e.sessionID
}

// Closing the transport must interrupt blocked TLS operations.
type secureTransport struct {
	*tls.Conn
}

func (c *secureTransport) Close() error {
	return c.Conn.NetConn().Close()
}

// EstablishSecureEngine owns raw on entry, including failure paths.
// The attempt context controls authentication only.
// The lifetime context controls the resulting engine.
func EstablishSecureEngine(
	lifetime context.Context,
	attempt context.Context,
	endpoint *authsession.Endpoint,
	raw net.Conn,
	limit int,
	targets map[string]string,
) (*SecureEngine, error) {
	if raw == nil {
		return nil, fmt.Errorf("transport required")
	}

	success := false

	defer func() {
		if !success {
			raw.Close()
		}
	}()

	if lifetime == nil || attempt == nil {
		return nil, fmt.Errorf("contexts required")
	}

	if err := lifetime.Err(); err != nil {
		return nil, err
	}

	if err := attempt.Err(); err != nil {
		return nil, err
	}

	if endpoint == nil || !endpoint.IsMultiplex() {
		return nil, fmt.Errorf("MUX endpoint required")
	}

	if limit < 1 || limit > MaxStreamsPerSession {
		return nil, fmt.Errorf("invalid stream limit")
	}

	initiator := endpoint.IsServer()

	if initiator && len(targets) != 0 {
		return nil, ErrSessionRole
	}

	if !initiator && len(targets) == 0 {
		return nil, fmt.Errorf("target mappings required")
	}

	// Cancel authentication if the engine lifetime ends.
	authCtx, cancel := context.WithCancel(attempt)
	defer cancel()

	stop := context.AfterFunc(lifetime, cancel)
	defer stop()

	authenticated, err := endpoint.Establish(
		authCtx, raw,
	)

	if err != nil {
		return nil, err
	}

	if authenticated == nil || authenticated.Conn == nil {
		return nil, fmt.Errorf("authenticated session required")
	}

	state := authenticated.Conn.ConnectionState()

	if state.Version != tls.VersionTLS13 ||
		state.NegotiatedProtocol != security.MuxALPN ||
		state.DidResume ||
		len(state.VerifiedChains) == 0 ||
		len(state.PeerCertificates) == 0 ||
		authenticated.NodeID == "" ||
		authenticated.ID == (security.SessionID{}) {

		return nil, fmt.Errorf("invalid authenticated session")
	}

	if err := authCtx.Err(); err != nil {
		return nil, err
	}

	if err := lifetime.Err(); err != nil {
		return nil, err
	}

	transport := &secureTransport{
		Conn: authenticated.Conn,
	}

	engine, err := NewEngine(
		lifetime,
		transport,
		limit,
		initiator,
		targets,
	)

	if err != nil {
		return nil, err
	}

	if err := authCtx.Err(); err != nil {
		engine.Close()
		<-engine.Done()
		return nil, err
	}

	if err := lifetime.Err(); err != nil {
		engine.Close()
		<-engine.Done()
		return nil, err
	}

	success = true

	return &SecureEngine{
		Engine:    engine,
		nodeID:    authenticated.NodeID,
		sessionID: authenticated.ID,
	}, nil
}
