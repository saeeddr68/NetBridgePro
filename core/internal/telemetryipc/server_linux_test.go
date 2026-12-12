//go:build linux

package telemetryipc

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLinuxTelemetrySocket(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root required")
	}

	dir, err := os.MkdirTemp(
		"/run", "nbp-telemetry-test-",
	)

	if err != nil {
		t.Fatal(err)
	}

	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "core.sock")

	stop, err := Start(
		context.Background(),
		path,
		testProvider{},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer stop()

	info, err := os.Lstat(path)

	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0600 {
		t.Fatal("incorrect socket permissions")
	}

	duplicate, err := Start(
		context.Background(),
		path,
		testProvider{},
	)

	if err == nil {
		duplicate()
		t.Fatal("duplicate IPC server accepted")
	}

	conn, err := net.DialUnix(
		"unix", nil,
		&net.UnixAddr{
			Name: path,
			Net:  "unix",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	defer conn.Close()

	conn.SetDeadline(
		time.Now().Add(3 * time.Second),
	)

	if _, err := conn.Write([]byte(
		`{"version":1,"action":"snapshot"}`,
	)); err != nil {
		t.Fatal(err)
	}

	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}

	data, err := io.ReadAll(
		io.LimitReader(conn, MaxResponse+1),
	)

	if err != nil {
		t.Fatal(err)
	}

	var response Response

	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}

	if !response.OK || response.Snapshot == nil {
		t.Fatal("snapshot unavailable")
	}

	if err := response.Snapshot.Validate(); err != nil {
		t.Fatal(err)
	}

	stop()

	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("socket not removed")
	}

	restart, err := Start(
		context.Background(),
		path,
		testProvider{},
	)

	if err != nil {
		t.Fatal(err)
	}

	restart()
}
