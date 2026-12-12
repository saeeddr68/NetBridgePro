package main

import (
	"errors"
	"strconv"
)

func livePortCLIRequest(
	args []string,
) (controlIPCRequest, error) {
	req := controlIPCRequest{
		Version: 1,
	}

	usage := errors.New(
		"usage: netbridge control-ipc status|ports-list|" +
			"ports-add PORT|ports-edit OLD NEW|ports-remove PORT",
	)

	if len(args) == 0 {
		return req, usage
	}

	port := &livePortRequest{}

	switch args[0] {
	case "status", "ports-list":
		if len(args) != 1 {
			return req, usage
		}
		req.Action = args[0]
		return req, nil

	case "ports-add":
		if len(args) != 2 {
			return req, usage
		}
		value, err := strconv.Atoi(args[1])
		if err != nil {
			return req, usage
		}
		port.Action = "add"
		port.NewPort = value

	case "ports-edit":
		if len(args) != 3 {
			return req, usage
		}
		oldPort, err := strconv.Atoi(args[1])
		if err != nil {
			return req, usage
		}
		newPort, err := strconv.Atoi(args[2])
		if err != nil {
			return req, usage
		}
		port.Action = "edit"
		port.OldPort = oldPort
		port.NewPort = newPort

	case "ports-remove":
		if len(args) != 2 {
			return req, usage
		}
		value, err := strconv.Atoi(args[1])
		if err != nil {
			return req, usage
		}
		port.Action = "remove"
		port.OldPort = value

	default:
		return req, usage
	}

	req.Action = "ports-change"
	req.Port = port

	return req, controlIPCValidate(req)
}
