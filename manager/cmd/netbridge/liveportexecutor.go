package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
)

func newLivePortNativeExecutor(
	coordinator *controlDecisionCoordinator,
	remote controlDuplexCaller,
	local controlParticipant,
	read livePortPairReader,
) (livePortPairExecutor, error) {
	if coordinator == nil ||
		remote == nil ||
		local == nil ||
		read == nil {
		return nil, errors.New(
			"native executor dependencies missing",
		)
	}

	peer, err := newControlDuplexPeer(remote)
	if err != nil {
		return nil, err
	}

	return func(
		ctx context.Context,
		nextIran, nextForeign []byte,
		iranSHA, foreignSHA [32]byte,
	) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		current, err := read(ctx)
		if err != nil {
			return err
		}

		if sha256.Sum256(current.Iran) != iranSHA ||
			sha256.Sum256(current.Foreign) != foreignSHA {
			return errors.New(
				"configuration changed; refresh required",
			)
		}

		if err := controlConfigMappingOnly(
			current.Iran, nextIran,
		); err != nil {
			return err
		}

		if err := controlConfigMappingOnly(
			current.Foreign, nextForeign,
		); err != nil {
			return err
		}

		iran, err := parseManagedPorts(nextIran)
		if err != nil {
			return err
		}

		foreign, err := parseManagedPorts(nextForeign)
		if err != nil {
			return err
		}

		if err := verifyPortPair(
			iran, foreign,
		); err != nil {
			return err
		}

		id, err := coordinator.Execute(
			ctx,
			peer,
			local,
			nextIran,
			nextForeign,
		)
		if err != nil {
			return fmt.Errorf(
				"port transaction %s: %w",
				id, err,
			)
		}

		return nil
	}, nil
}
