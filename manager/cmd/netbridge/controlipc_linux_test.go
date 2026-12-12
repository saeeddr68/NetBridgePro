package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestControlIPCRealUnixSocket(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root required for native IPC test")
	}

	dir, err := os.MkdirTemp(
		"/run", "nbp-ipc-test-",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	var connected atomic.Bool

	stop, err := controlIPCStart(
		ctx,
		dir,
		"Client",
		connected.Load,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	path := filepath.Join(dir, "control.sock")

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0600 ||
		info.Mode()&os.ModeSocket == 0 {
		t.Fatal("unsafe socket permissions")
	}

	for _, state := range []bool{
		false, true, false, true,
	} {
		connected.Store(state)

		response, err := controlIPCQuery(ctx, path)
		if err != nil {
			t.Fatal(err)
		}

		if response.Role != "Client" ||
			response.Connected != state {
			t.Fatal("incorrect IPC status")
		}
	}

	second, err := controlIPCStart(
		ctx,
		dir,
		"Client",
		connected.Load,
	)

	if err == nil {
		second()
		t.Fatal("duplicate IPC listener accepted")
	}

	stop()

	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("socket not removed")
	}

	if _, err := controlIPCQuery(ctx, path); err == nil {
		t.Fatal("offline IPC reported success")
	}
}
