package main

import (
	"errors"
	"fmt"
)

type livePortRequest struct {
	Action  string `json:"action"`
	OldPort int    `json:"old_port,omitempty"`
	NewPort int    `json:"new_port,omitempty"`
}

func livePortPrepare(
	iranData, foreignData []byte,
	request livePortRequest,
) ([]byte, []byte, error) {
	iran, err := parseManagedPorts(iranData)
	if err != nil {
		return nil, nil, err
	}

	foreign, err := parseManagedPorts(foreignData)
	if err != nil {
		return nil, nil, err
	}

	if err := verifyPortPair(iran, foreign); err != nil {
		return nil, nil, err
	}

	if request.Action != "add" &&
		request.Action != "edit" &&
		request.Action != "remove" {
		return nil, nil, errors.New("invalid port action")
	}

	if request.Action != "remove" {
		if request.NewPort < 1 ||
			request.NewPort > 65535 ||
			request.NewPort == iran.TunnelPort {
			return nil, nil, errors.New("invalid new port")
		}
	}

	if request.Action == "add" && request.OldPort != 0 {
		return nil, nil, errors.New("unexpected old port")
	}

	if request.Action == "remove" && request.NewPort != 0 {
		return nil, nil, errors.New("unexpected new port")
	}

	if request.Action == "edit" &&
		request.OldPort == request.NewPort {
		return nil, nil, errors.New("port unchanged")
	}

	var selected managedPortRow
	matches := 0

	for _, row := range iran.Rows {
		if request.Action != "remove" &&
			(row.ForeignPort == request.NewPort ||
				row.IranPort == request.NewPort) {
			return nil, nil, errors.New("port already configured")
		}

		if row.ForeignPort == request.OldPort {
			selected = row
			matches++
		}
	}

	var edit portEditRequest

	switch request.Action {
	case "add":
		if len(iran.Rows) == 0 {
			return nil, nil, errors.New("no existing node")
		}

		node := iran.Rows[0].NodeID

		for _, row := range iran.Rows {
			if row.NodeID != node {
				return nil, nil, errors.New("multiple node identities")
			}
		}

		name := fmt.Sprintf("tcp-%d", request.NewPort)

		edit = portEditRequest{
			Action:      portEditAdd,
			Name:        name,
			NodeID:      node,
			IranPort:    request.NewPort,
			ForeignPort: request.NewPort,
		}

	case "edit":
		if matches != 1 {
			return nil, nil, errors.New("port missing or ambiguous")
		}

		publicPort := selected.IranPort

		if selected.IranPort == selected.ForeignPort {
			publicPort = request.NewPort
		}

		edit = portEditRequest{
			Action:      portEditUpdate,
			Name:        selected.Name,
			NodeID:      selected.NodeID,
			IranPort:    publicPort,
			ForeignPort: request.NewPort,
		}

	case "remove":
		if matches != 1 {
			return nil, nil, errors.New("port missing or ambiguous")
		}

		edit = portEditRequest{
			Action: portEditRemove,
			Name:   selected.Name,
		}
	}

	nextIran, nextForeign, err := prepareManagedPortPair(
		iranData, foreignData, edit,
	)
	if err != nil {
		return nil, nil, err
	}

	if err := controlConfigMappingOnly(
		iranData, nextIran,
	); err != nil {
		return nil, nil, err
	}

	if err := controlConfigMappingOnly(
		foreignData, nextForeign,
	); err != nil {
		return nil, nil, err
	}

	return nextIran, nextForeign, nil
}
