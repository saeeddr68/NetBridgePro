package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
)

func livePortReadNativeConfig(
	role string,
) ([]byte, error) {
	if err := controlServicePrivatePath(
		controlNativeConfig, false,
	); err != nil {
		return nil, err
	}

	data, err := controlConfigRead(
		controlNativeConfig,
		managedMaxConfigSize,
	)
	if err != nil {
		return nil, err
	}

	inventory, err := parseManagedPorts(data)
	if err != nil {
		return nil, err
	}

	if inventory.Role != role {
		return nil, errors.New("configuration role mismatch")
	}

	return data, nil
}

func livePortNativePairReader(
	remote controlDuplexCaller,
) livePortPairReader {
	return func(
		ctx context.Context,
	) (livePortPairSnapshot, error) {
		var result livePortPairSnapshot

		if remote == nil {
			return result, errors.New("remote unavailable")
		}

		foreign, err := livePortReadNativeConfig("Client")
		if err != nil {
			return result, err
		}

		var randomID [16]byte

		if _, err := rand.Read(randomID[:]); err != nil {
			return result, err
		}

		var iran []byte

		err = remote.Call(
			controlWithResponseSink(ctx, &iran),
			controlTransportRequest{
				Version: 1,
				ID:      hex.EncodeToString(randomID[:]),
				Action:  "ports-read",
			},
		)
		if err != nil {
			return result, err
		}

		inventory, err := parseManagedPorts(iran)
		if err != nil {
			return result, err
		}

		if inventory.Role != "Server" {
			return result, errors.New("remote role mismatch")
		}

		result.Iran = iran
		result.Foreign = foreign

		return result, nil
	}
}
