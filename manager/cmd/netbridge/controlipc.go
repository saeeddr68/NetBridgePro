package main

import (
	"encoding/json"
	"errors"
	"io"
)

const controlIPCMax = 262144

type controlIPCRequest struct {
	Port    *livePortRequest `json:"port,omitempty"`
	Version int              `json:"version"`
	Action  string           `json:"action"`
}

type controlIPCResponse struct {
	Inventory *managedPortInventory `json:"inventory,omitempty"`
	Version   int                   `json:"version"`
	OK        bool                  `json:"ok"`
	Role      string                `json:"role,omitempty"`
	Connected bool                  `json:"connected"`
	Error     string                `json:"error,omitempty"`
}

func controlIPCDecode(
	r io.Reader,
	value any,
) error {
	data, err := io.ReadAll(
		io.LimitReader(r, controlIPCMax+1),
	)
	if err != nil {
		return err
	}

	if len(data) == 0 || len(data) > controlIPCMax {
		return errors.New("invalid IPC message size")
	}

	if _, err := controlConfigObject(data); err != nil {
		return err
	}

	return json.Unmarshal(data, value)
}

func controlIPCValidate(
	req controlIPCRequest,
) error {
	if req.Version != 1 {
		return errors.New("unsupported IPC version")
	}

	switch req.Action {
	case "status", "ports-list":
		if req.Port != nil {
			return errors.New("unexpected port request")
		}

	case "ports-change":
		if req.Port == nil {
			return errors.New("missing port request")
		}

		switch req.Port.Action {
		case "add":
			if req.Port.OldPort != 0 ||
				req.Port.NewPort < 1 ||
				req.Port.NewPort > 65535 {
				return errors.New("invalid add request")
			}

		case "edit":
			if req.Port.OldPort < 1 ||
				req.Port.OldPort > 65535 ||
				req.Port.NewPort < 1 ||
				req.Port.NewPort > 65535 ||
				req.Port.OldPort == req.Port.NewPort {
				return errors.New("invalid edit request")
			}

		case "remove":
			if req.Port.OldPort < 1 ||
				req.Port.OldPort > 65535 ||
				req.Port.NewPort != 0 {
				return errors.New("invalid remove request")
			}

		default:
			return errors.New("invalid port action")
		}

	default:
		return errors.New("unsupported IPC action")
	}

	return nil
}
