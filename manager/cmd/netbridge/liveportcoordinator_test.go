package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
)

func TestLivePortCoordinatorLifecycle(t *testing.T) {
	iran, foreign := managedEditorPair()

	pair := livePortPairSnapshot{
		Iran:    iran,
		Foreign: foreign,
	}

	executions := 0

	coordinator, err := newLivePortCoordinator(
		func(ctx context.Context) (
			livePortPairSnapshot, error,
		) {
			return pair, nil
		},
		func(
			ctx context.Context,
			nextIran, nextForeign []byte,
			iranSHA, foreignSHA [32]byte,
		) error {
			if sha256.Sum256(pair.Iran) != iranSHA ||
				sha256.Sum256(pair.Foreign) != foreignSHA {
				return errors.New("stale configuration")
			}

			pair.Iran = nextIran
			pair.Foreign = nextForeign
			executions++
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	before, err := coordinator.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}

	used := map[int]bool{
		before.TunnelPort: true,
	}

	for _, row := range before.Rows {
		used[row.IranPort] = true
		used[row.ForeignPort] = true
	}

	ports := []int{}

	for p := 30000; p < 65535; p++ {
		if !used[p] {
			ports = append(ports, p)
		}

		if len(ports) == 2 {
			break
		}
	}

	if len(ports) != 2 {
		t.Fatal("test ports unavailable")
	}

	first, second := ports[0], ports[1]

	requests := []livePortRequest{
		{Action: "add", NewPort: first},
		{Action: "edit", OldPort: first, NewPort: second},
		{Action: "remove", OldPort: second},
	}

	for _, request := range requests {
		if err := coordinator.Apply(
			ctx, request,
		); err != nil {
			t.Fatal(request.Action, err)
		}

		if _, err := coordinator.Inventory(ctx); err != nil {
			t.Fatal(err)
		}
	}

	after, err := coordinator.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(after.Rows) != len(before.Rows) {
		t.Fatal("mapping count mismatch")
	}

	if executions != 3 {
		t.Fatal("execution count mismatch")
	}

	if err := coordinator.Apply(
		ctx,
		livePortRequest{
			Action:  "add",
			NewPort: 65536,
		},
	); err == nil {
		t.Fatal("invalid request accepted")
	}

	if executions != 3 {
		t.Fatal("invalid request reached executor")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	if err := coordinator.Apply(
		cancelled,
		livePortRequest{
			Action:  "add",
			NewPort: first,
		},
	); err == nil {
		t.Fatal("cancelled request accepted")
	}
}

func TestLivePortCoordinatorMissingDependencies(
	t *testing.T,
) {
	if _, err := newLivePortCoordinator(
		nil, nil,
	); err == nil {
		t.Fatal("missing dependencies accepted")
	}
}
