package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"
)

func portMenuRole(role string) bool { return role == "Client" || role == "Server" }
func portProxyTimeout(action string) time.Duration {
	if action == "ports-proxy" {
		return 3 * time.Minute
	}
	return controlTransportTimeout
}
func decodePortProxy(data []byte) (controlIPCRequest, error) {
	var req controlIPCRequest
	if len(data) == 0 || len(data) > 1024 {
		return req, errors.New("invalid proxy size")
	}
	if err := controlIPCDecode(bytes.NewReader(data), &req); err != nil {
		return req, err
	}
	if req.Action != "ports-list" && req.Action != "ports-change" {
		return req, errors.New("invalid proxy action")
	}
	return req, controlIPCValidate(req)
}
func servePortProxy(ctx context.Context, req controlIPCRequest, ports *livePortCoordinator) (*managedPortInventory, error) {
	if err := controlIPCValidate(req); err != nil {
		return nil, err
	}
	switch req.Action {
	case "ports-change":
		return nil, ports.Apply(ctx, *req.Port)
	case "ports-list":
		inv, err := ports.Inventory(ctx)
		return &inv, err
	}
	return nil, errors.New("invalid proxy action")
}
func portProxyClientHandler(next controlTransportHandler, handle func(context.Context, controlIPCRequest) (*managedPortInventory, error)) controlTransportHandler {
	return func(ctx context.Context, req controlTransportRequest) error {
		if req.Action != "ports-proxy" {
			return next(ctx, req)
		}
		if err := controlTransportValidate(req); err != nil {
			return err
		}
		local, err := decodePortProxy(req.Config)
		if err != nil {
			return err
		}
		inv, err := handle(ctx, local)
		if err != nil {
			return err
		}
		if local.Action == "ports-change" {
			return nil
		}
		if inv == nil {
			return errors.New("missing inventory")
		}
		data, err := json.Marshal(inv)
		if err != nil {
			return err
		}
		return controlSetResponseData(ctx, data)
	}
}
func portProxyForward(remote controlDuplexCaller) func(context.Context, controlIPCRequest) (*managedPortInventory, error) {
	return func(ctx context.Context, req controlIPCRequest) (*managedPortInventory, error) {
		if err := controlIPCValidate(req); err != nil {
			return nil, err
		}
		data, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		id, err := controlNewID()
		if err != nil {
			return nil, err
		}
		var response []byte
		err = remote.Call(controlWithResponseSink(ctx, &response), controlTransportRequest{Version: 1, ID: id, Action: "ports-proxy", Config: data})
		if err != nil {
			return nil, err
		}
		if req.Action == "ports-change" {
			if len(response) != 0 {
				return nil, errors.New("unexpected proxy response")
			}
			return nil, nil
		}
		var inv managedPortInventory
		if err := json.Unmarshal(response, &inv); err != nil {
			return nil, err
		}
		if inv.Role != "Server" {
			return nil, errors.New("invalid inventory role")
		}
		return &inv, nil
	}
}
