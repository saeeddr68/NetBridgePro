package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Each participant must implement idempotent,
// transaction-scoped operations.
type portCoordinatorPeer interface {
	Prepare(context.Context, string, []byte) error
	Apply(context.Context, string) error
	Verify(context.Context, string) error
	Rollback(context.Context, string) error
}

type portCoordinator struct {
	mu sync.Mutex
}

func (c *portCoordinator) Execute(
	ctx context.Context,
	id string,
	iran, foreign portCoordinatorPeer,
	iranConfig, foreignConfig []byte,
) error {
	if !c.mu.TryLock() {
		return errors.New("port transaction already running")
	}
	defer c.mu.Unlock()

	if id == "" || iran == nil || foreign == nil {
		return errors.New("invalid transaction")
	}

	left, err := parseManagedPorts(iranConfig)
	if err != nil {
		return fmt.Errorf("server configuration: %w", err)
	}

	right, err := parseManagedPorts(foreignConfig)
	if err != nil {
		return fmt.Errorf("client configuration: %w", err)
	}

	if left.Role != "Server" ||
		right.Role != "Client" ||
		left.TunnelPort != right.TunnelPort ||
		len(left.Rows) != len(right.Rows) {
		return errors.New("inconsistent configuration pair")
	}

	for _, a := range left.Rows {
		found := false
		for _, b := range right.Rows {
			if a.Name == b.Name &&
				a.NodeID == b.NodeID &&
				a.Protocol == b.Protocol &&
				a.TargetAddress == b.TargetAddress {
				found = true
				break
			}
		}
		if !found {
			return errors.New("mapping pair mismatch")
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	var attempted []portCoordinatorPeer

	rollback := func(cause error) error {
		result := cause
		for i := len(attempted) - 1; i >= 0; i-- {
			recovery, cancel := context.WithTimeout(
				context.Background(), 30*time.Second,
			)
			err := attempted[i].Rollback(recovery, id)
			cancel()
			if err != nil {
				result = errors.Join(result,
					fmt.Errorf("rollback incomplete: %w", err))
			}
		}
		return result
	}

	attempted = append(attempted, foreign)
	if err := foreign.Prepare(ctx, id, foreignConfig); err != nil {
		return rollback(fmt.Errorf("client prepare: %w", err))
	}

	attempted = append(attempted, iran)
	if err := iran.Prepare(ctx, id, iranConfig); err != nil {
		return rollback(fmt.Errorf("server prepare: %w", err))
	}

	if err := foreign.Apply(ctx, id); err != nil {
		return rollback(fmt.Errorf("client apply: %w", err))
	}

	if err := iran.Apply(ctx, id); err != nil {
		return rollback(fmt.Errorf("server apply: %w", err))
	}

	if err := foreign.Verify(ctx, id); err != nil {
		return rollback(fmt.Errorf("client verify: %w", err))
	}

	if err := iran.Verify(ctx, id); err != nil {
		return rollback(fmt.Errorf("server verify: %w", err))
	}

	if err := ctx.Err(); err != nil {
		return rollback(err)
	}

	return nil
}
