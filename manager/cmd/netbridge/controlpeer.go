package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
)

type controlRemotePeer struct {
	address   string
	tlsConfig *tls.Config
}

var _ portCoordinatorPeer = (*controlRemotePeer)(nil)

func newControlRemotePeer(
	address string,
	cfg *tls.Config,
) (*controlRemotePeer, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("invalid peer endpoint")
	}

	if cfg == nil ||
		cfg.InsecureSkipVerify ||
		cfg.VerifyConnection == nil ||
		cfg.RootCAs == nil ||
		cfg.ServerName == "" ||
		len(cfg.Certificates) == 0 ||
		cfg.MinVersion != tls.VersionTLS13 ||
		cfg.MaxVersion != tls.VersionTLS13 {
		return nil, errors.New("invalid peer TLS policy")
	}

	return &controlRemotePeer{
		address:   address,
		tlsConfig: cfg.Clone(),
	}, nil
}

func (p *controlRemotePeer) call(
	ctx context.Context,
	id, action string,
	config []byte,
) error {
	return controlTransportCall(
		ctx, p.address, p.tlsConfig,
		controlTransportRequest{
			Version: 1,
			ID:      id,
			Action:  action,
			Config:  config,
		},
	)
}

func (p *controlRemotePeer) Prepare(
	ctx context.Context,
	id string,
	config []byte,
) error {
	return p.call(ctx, id, "prepare", config)
}

func (p *controlRemotePeer) Apply(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "apply", nil)
}

func (p *controlRemotePeer) Verify(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "verify", nil)
}

func (p *controlRemotePeer) Rollback(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "rollback", nil)
}

func (p *controlRemotePeer) Commit(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "commit", nil)
}

func (p *controlRemotePeer) Status(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "status", nil)
}

// The participant backend is responsible for durable
// state, authorization and idempotent transitions.
type controlParticipant interface {
	portCoordinatorPeer
	Commit(context.Context, string) error
	Status(context.Context, string) error
}

func controlParticipantHandler(
	participant controlParticipant,
) controlTransportHandler {
	return func(
		ctx context.Context,
		req controlTransportRequest,
	) error {
		if participant == nil {
			return errors.New("participant unavailable")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := controlTransportValidate(req); err != nil {
			return err
		}

		switch req.Action {
		case "prepare":
			return participant.Prepare(
				ctx, req.ID, req.Config,
			)
		case "apply":
			return participant.Apply(ctx, req.ID)
		case "verify":
			return participant.Verify(ctx, req.ID)
		case "rollback":
			return participant.Rollback(ctx, req.ID)
		case "commit":
			return participant.Commit(ctx, req.ID)
		case "status":
			return participant.Status(ctx, req.ID)
		default:
			return errors.New("unsupported action")
		}
	}
}
