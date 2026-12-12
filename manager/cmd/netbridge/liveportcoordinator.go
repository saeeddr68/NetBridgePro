package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
)

type livePortPairSnapshot struct {
	Iran    []byte
	Foreign []byte
}

type livePortPairReader func(
	context.Context,
) (livePortPairSnapshot, error)

type livePortPairExecutor func(
	context.Context,
	[]byte,
	[]byte,
	[32]byte,
	[32]byte,
) error

type livePortCoordinator struct {
	mu      sync.Mutex
	read    livePortPairReader
	execute livePortPairExecutor
}

func newLivePortCoordinator(
	read livePortPairReader,
	execute livePortPairExecutor,
) (*livePortCoordinator, error) {
	if read == nil || execute == nil {
		return nil, errors.New(
			"missing live port dependencies",
		)
	}

	return &livePortCoordinator{
		read:    read,
		execute: execute,
	}, nil
}

func (c *livePortCoordinator) Apply(
	ctx context.Context,
	request livePortRequest,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	current, err := c.read(ctx)
	if err != nil {
		return fmt.Errorf(
			"read port pair: %w", err,
		)
	}

	iranSHA := sha256.Sum256(current.Iran)
	foreignSHA := sha256.Sum256(current.Foreign)

	nextIran, nextForeign, err := livePortPrepare(
		current.Iran,
		current.Foreign,
		request,
	)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return c.execute(
		ctx,
		nextIran,
		nextForeign,
		iranSHA,
		foreignSHA,
	)
}

func (c *livePortCoordinator) Inventory(
	ctx context.Context,
) (managedPortInventory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var empty managedPortInventory

	if err := ctx.Err(); err != nil {
		return empty, err
	}

	pair, err := c.read(ctx)
	if err != nil {
		return empty, err
	}

	iran, err := parseManagedPorts(pair.Iran)
	if err != nil {
		return empty, err
	}

	foreign, err := parseManagedPorts(pair.Foreign)
	if err != nil {
		return empty, err
	}

	if err := verifyPortPair(iran, foreign); err != nil {
		return empty, err
	}

	return iran, nil
}
