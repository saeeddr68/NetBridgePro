package main

import (
	"context"
	"encoding/json"
	"testing"
)

type portProxyTestCaller struct{ handler controlTransportHandler }

func (c portProxyTestCaller) Call(ctx context.Context, req controlTransportRequest) error {
	var res controlTransportResponse
	if err := c.handler(controlResponseContext(ctx, &res), req); err != nil {
		return err
	}
	return controlAcceptResponseData(ctx, res.Data)
}
func TestPortProxyRoundTrip(t *testing.T) {
	calls := 0
	h := portProxyClientHandler(nil, func(ctx context.Context, req controlIPCRequest) (*managedPortInventory, error) {
		calls++
		if req.Action == "ports-list" {
			return &managedPortInventory{Role: "Server"}, nil
		}
		return nil, nil
	})
	f := portProxyForward(portProxyTestCaller{h})
	if _, err := f(context.Background(), controlIPCRequest{Version: 1, Action: "ports-list"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f(context.Background(), controlIPCRequest{Version: 1, Action: "ports-change", Port: &livePortRequest{Action: "add", NewPort: 8443}}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	b, _ := json.Marshal(controlIPCRequest{Version: 1, Action: "status"})
	if _, err := decodePortProxy(b); err == nil {
		t.Fatal("status accepted")
	}
}
