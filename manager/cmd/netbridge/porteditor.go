package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
)

type portEditAction string

const (
	portEditAdd    portEditAction = "add"
	portEditUpdate portEditAction = "edit"
	portEditRemove portEditAction = "remove"
)

type portEditRequest struct {
	Action      portEditAction
	Name        string
	NodeID      string
	IranPort    int
	ForeignPort int
}

var portEditIdentity = regexp.MustCompile(
	`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`,
)

func validatePortEdit(r portEditRequest) error {
	switch r.Action {
	case portEditAdd, portEditUpdate, portEditRemove:
	default:
		return fmt.Errorf("unsupported port action")
	}

	if !portEditIdentity.MatchString(r.Name) {
		return fmt.Errorf("invalid mapping name")
	}

	if r.Action == portEditRemove {
		return nil
	}

	if !portEditIdentity.MatchString(r.NodeID) {
		return fmt.Errorf("invalid node identity")
	}

	if r.IranPort < 1 || r.IranPort > 65535 ||
		r.ForeignPort < 1 || r.ForeignPort > 65535 {
		return fmt.Errorf("invalid port number")
	}

	return nil
}

func editManagedPortConfig(
	data []byte,
	request portEditRequest,
) ([]byte, error) {
	if err := validatePortEdit(request); err != nil {
		return nil, err
	}

	inventory, err := parseManagedPorts(data)

	if err != nil {
		return nil, err
	}

	var document map[string]json.RawMessage

	if err := json.Unmarshal(data, &document); err != nil {
		return nil, err
	}

	var mappings []map[string]json.RawMessage

	if err := json.Unmarshal(
		document["mappings"], &mappings,
	); err != nil {
		return nil, err
	}

	index := -1

	for i, row := range inventory.Rows {
		if row.Name == request.Name {
			index = i
			break
		}
	}

	switch request.Action {
	case portEditAdd:
		if index >= 0 {
			return nil, fmt.Errorf("mapping already exists")
		}

		if len(mappings) >= 256 {
			return nil, fmt.Errorf("mapping limit reached")
		}

		mappings = append(
			mappings,
			make(map[string]json.RawMessage),
		)

		index = len(mappings) - 1

	case portEditUpdate:
		if index < 0 {
			return nil, fmt.Errorf("mapping not found")
		}

		if inventory.Rows[index].NodeID != request.NodeID {
			return nil, fmt.Errorf(
				"changing mapping ownership is not supported",
			)
		}

	case portEditRemove:
		if index < 0 {
			return nil, fmt.Errorf("mapping not found")
		}

		if len(mappings) == 1 {
			return nil, fmt.Errorf(
				"cannot remove the last mapping",
			)
		}

		mappings = append(
			mappings[:index], mappings[index+1:]...,
		)
	}

	if request.Action != portEditRemove {
		listenHost := ""
		targetHost := "127.0.0.1"

		if request.Action == portEditUpdate {
			previous := inventory.Rows[index]

			targetHost, _, err = net.SplitHostPort(
				previous.TargetAddress,
			)

			if err != nil {
				return nil, err
			}

			if inventory.Role == "Server" {
				listenHost, _, err = net.SplitHostPort(
					previous.ListenAddress,
				)

				if err != nil {
					return nil, err
				}
			}
		}

		listen := ""

		if inventory.Role == "Server" {
			listen = net.JoinHostPort(
				listenHost,
				strconv.Itoa(request.IranPort),
			)
		}

		fields := map[string]string{
			"name":     request.Name,
			"node_id":  request.NodeID,
			"protocol": "tcp",
			"listen":   listen,
			"target": net.JoinHostPort(
				targetHost,
				strconv.Itoa(request.ForeignPort),
			),
		}

		for key, value := range fields {
			encoded, err := json.Marshal(value)

			if err != nil {
				return nil, err
			}

			mappings[index][key] = encoded
		}
	}

	encoded, err := json.Marshal(mappings)

	if err != nil {
		return nil, err
	}

	document["mappings"] = encoded

	result, err := json.MarshalIndent(
		document, "", "  ",
	)

	if err != nil {
		return nil, err
	}

	if _, err := parseManagedPorts(result); err != nil {
		return nil, err
	}

	return result, nil
}

func verifyPortPair(
	iran, foreign managedPortInventory,
) error {
	if iran.Role != "Server" ||
		foreign.Role != "Client" {
		return fmt.Errorf("incorrect configuration roles")
	}

	if iran.TunnelPort != foreign.TunnelPort {
		return fmt.Errorf("tunnel port mismatch")
	}

	if len(iran.Rows) != len(foreign.Rows) {
		return fmt.Errorf("mapping count mismatch")
	}

	remote := make(map[string]managedPortRow)

	for _, row := range foreign.Rows {
		remote[row.Name] = row
	}

	for _, row := range iran.Rows {
		peer, exists := remote[row.Name]

		if !exists ||
			peer.NodeID != row.NodeID ||
			peer.Protocol != row.Protocol ||
			peer.TargetAddress != row.TargetAddress {
			return fmt.Errorf(
				"mapping mismatch: %s", row.Name,
			)
		}
	}

	return nil
}

func prepareManagedPortPair(
	iranData, foreignData []byte,
	request portEditRequest,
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

	nextIran, err := editManagedPortConfig(
		iranData, request,
	)

	if err != nil {
		return nil, nil, err
	}

	nextForeign, err := editManagedPortConfig(
		foreignData, request,
	)

	if err != nil {
		clear(nextIran)
		return nil, nil, err
	}

	iran, err = parseManagedPorts(nextIran)

	if err != nil {
		clear(nextIran)
		clear(nextForeign)
		return nil, nil, err
	}

	foreign, err = parseManagedPorts(nextForeign)

	if err != nil {
		clear(nextIran)
		clear(nextForeign)
		return nil, nil, err
	}

	if err := verifyPortPair(iran, foreign); err != nil {
		clear(nextIran)
		clear(nextForeign)
		return nil, nil, err
	}

	return bytes.Clone(nextIran),
		bytes.Clone(nextForeign), nil
}
