package main

import (
	"context"
	"errors"
)

type controlDuplexCaller interface {
	Call(context.Context, controlTransportRequest) error
}

type controlDuplexPeer struct {
	caller controlDuplexCaller
}

var _ controlParticipant = (*controlDuplexPeer)(nil)

func newControlDuplexPeer(
	caller controlDuplexCaller,
) (*controlDuplexPeer, error) {
	if caller == nil {
		return nil, errors.New("duplex caller required")
	}

	return &controlDuplexPeer{
		caller: caller,
	}, nil
}

func (p *controlDuplexPeer) call(
	ctx context.Context,
	id, action string,
	config []byte,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if p == nil || p.caller == nil {
		return errors.New("duplex peer unavailable")
	}

	req := controlTransportRequest{
		Version: 1,
		ID:      id,
		Action:  action,
		Config:  config,
	}

	if err := controlTransportValidate(req); err != nil {
		return err
	}

	return p.caller.Call(ctx, req)
}

func (p *controlDuplexPeer) Prepare(
	ctx context.Context,
	id string,
	config []byte,
) error {
	return p.call(ctx, id, "prepare", config)
}

func (p *controlDuplexPeer) Apply(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "apply", nil)
}

func (p *controlDuplexPeer) Verify(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "verify", nil)
}

func (p *controlDuplexPeer) Commit(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "commit", nil)
}

func (p *controlDuplexPeer) Rollback(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "rollback", nil)
}

func (p *controlDuplexPeer) Status(
	ctx context.Context, id string,
) error {
	return p.call(ctx, id, "status", nil)
}
