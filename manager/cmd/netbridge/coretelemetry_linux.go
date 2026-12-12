//go:build linux

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func queryCoreTelemetry(
	expectedPID int,
) (Snapshot, error) {
	if os.Geteuid() != 0 || expectedPID <= 0 {
		return Snapshot{}, errors.New("root required")
	}

	path := coreTelemetrySocket

	dir, err := os.Lstat(filepath.Dir(path))

	if err != nil {
		return Snapshot{}, err
	}

	dirStat, ok := dir.Sys().(*syscall.Stat_t)

	if !ok || dirStat.Uid != 0 ||
		!dir.IsDir() || dir.Mode().Perm() != 0700 {
		return Snapshot{}, errors.New(
			"untrusted telemetry directory",
		)
	}

	info, err := os.Lstat(path)

	if err != nil {
		return Snapshot{}, err
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	if !ok || stat.Uid != 0 ||
		info.Mode()&os.ModeSocket == 0 ||
		info.Mode().Perm() != 0600 {
		return Snapshot{}, errors.New(
			"untrusted telemetry socket",
		)
	}

	conn, err := net.DialTimeout(
		"unix", path, 2*time.Second,
	)

	if err != nil {
		return Snapshot{}, err
	}

	defer conn.Close()

	unix, ok := conn.(*net.UnixConn)

	if !ok {
		return Snapshot{}, errors.New("invalid Unix connection")
	}

	raw, err := unix.SyscallConn()

	if err != nil {
		return Snapshot{}, err
	}

	var credential *syscall.Ucred
	var credentialErr error

	err = raw.Control(func(fd uintptr) {
		credential, credentialErr =
			syscall.GetsockoptUcred(
				int(fd),
				syscall.SOL_SOCKET,
				syscall.SO_PEERCRED,
			)
	})

	if err != nil || credentialErr != nil ||
		credential == nil ||
		credential.Uid != 0 ||
		int(credential.Pid) != expectedPID {
		return Snapshot{}, errors.New(
			"telemetry peer identity mismatch",
		)
	}

	if err := unix.SetDeadline(
		time.Now().Add(2 * time.Second),
	); err != nil {
		return Snapshot{}, err
	}

	request := []byte(
		`{"version":1,"action":"snapshot"}`,
	)

	n, err := unix.Write(request)

	if err != nil {
		return Snapshot{}, err
	}

	if n != len(request) {
		return Snapshot{}, io.ErrShortWrite
	}

	if err := unix.CloseWrite(); err != nil {
		return Snapshot{}, err
	}

	data, err := io.ReadAll(
		io.LimitReader(
			unix, coreTelemetryMaxResponse+1,
		),
	)

	if err != nil {
		return Snapshot{}, err
	}

	return decodeCoreTelemetry(data, time.Now())
}
