package main

import (
	"context"
	"testing"
)

func TestControlAuthorizationRolePolicy(t *testing.T) {
	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	calls := 0

	handler := func(
		context.Context,
		controlTransportRequest,
	) error {
		calls++
		return nil
	}

	ctx := context.Background()

	server := controlAuthorizeRemote("Server", handler)
	client := controlAuthorizeRemote("Client", handler)
	unknown := controlAuthorizeRemote("unknown", handler)

	a, _ := managedEditorPair()

	for _, action := range []string{
		"prepare", "apply", "verify",
		"commit", "rollback", "status",
	} {
		req := controlTransportRequest{
			Version: 1,
			ID:      id,
			Action:  action,
		}

		if action == "prepare" {
			req.Config = a
		}

		if err := server(ctx, req); err != nil {
			t.Fatal(action, err)
		}

		before := calls
		err := client(ctx, req)

		if action == "status" {
			if err != nil || calls != before+1 {
				t.Fatal("status rejected")
			}
		} else if err == nil || calls != before {
			t.Fatal("unauthorized mutation accepted")
		}

		if unknown(ctx, req) == nil {
			t.Fatal("unknown role accepted")
		}
	}
}
