//go:build linux

package telemetryipc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"netbridgepro/internal/telemetry"
)

func privateDirectory(path string) error {
	if !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return errors.New("invalid IPC directory")
	}

	parent := filepath.Dir(path)

	for {
		info, err := os.Lstat(parent)

		if err != nil {
			return err
		}

		stat, ok := info.Sys().(*syscall.Stat_t)

		if !ok || stat.Uid != 0 ||
			!info.IsDir() ||
			info.Mode().Perm()&0022 != 0 {
			return errors.New("untrusted IPC parent")
		}

		next := filepath.Dir(parent)

		if next == parent {
			break
		}

		parent = next
	}

	if err := os.Mkdir(path, 0700); err != nil &&
		!os.IsExist(err) {
		return err
	}

	info, err := os.Lstat(path)

	if err != nil {
		return err
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	if !ok || stat.Uid != 0 ||
		!info.IsDir() ||
		info.Mode().Perm() != 0700 {
		return errors.New("insecure IPC directory")
	}

	return nil
}

func rootPeer(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()

	if err != nil {
		return false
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

	return err == nil &&
		credentialErr == nil &&
		credential != nil &&
		credential.Uid == 0
}

func acquireLock(path string) (*os.File, error) {
	fd, err := syscall.Open(
		path,
		syscall.O_CREAT|
			syscall.O_RDWR|
			syscall.O_CLOEXEC|
			syscall.O_NOFOLLOW|
			syscall.O_NONBLOCK,
		0600,
	)

	if err != nil {
		return nil, err
	}

	file := os.NewFile(uintptr(fd), path)

	var stat syscall.Stat_t

	if err := syscall.Fstat(fd, &stat); err != nil {
		file.Close()
		return nil, err
	}

	if stat.Uid != 0 ||
		stat.Nlink != 1 ||
		stat.Mode&syscall.S_IFMT != syscall.S_IFREG ||
		stat.Mode&0777 != 0600 {
		file.Close()
		return nil, errors.New("insecure IPC lock")
	}

	if err := syscall.Flock(
		fd,
		syscall.LOCK_EX|syscall.LOCK_NB,
	); err != nil {
		file.Close()
		return nil, errors.New("IPC already running")
	}

	return file, nil
}

func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)

	if os.IsNotExist(err) {
		return nil
	}

	if err != nil {
		return err
	}

	stat, ok := info.Sys().(*syscall.Stat_t)

	if !ok || stat.Uid != 0 ||
		info.Mode()&os.ModeSocket == 0 ||
		info.Mode().Perm() != 0600 {
		return errors.New("unsafe existing socket")
	}

	conn, err := net.DialTimeout(
		"unix", path, 500*time.Millisecond,
	)

	if err == nil {
		conn.Close()
		return errors.New("IPC socket already active")
	}

	if !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}

	return os.Remove(path)
}

// Start creates a root-only, read-only telemetry endpoint.
// The returned stop function waits for all handlers to exit.
func Start(
	ctx context.Context,
	path string,
	provider telemetry.Provider,
) (func(), error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("telemetry IPC requires root")
	}

	if provider == nil {
		return nil, errors.New("missing telemetry provider")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := privateDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}

	lock, err := acquireLock(path + ".lock")

	if err != nil {
		return nil, err
	}

	if err := removeStaleSocket(path); err != nil {
		lock.Close()
		return nil, err
	}

	listener, err := net.ListenUnix(
		"unix",
		&net.UnixAddr{
			Name: path,
			Net:  "unix",
		},
	)

	if err != nil {
		lock.Close()
		return nil, err
	}

	listener.SetUnlinkOnClose(true)

	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		lock.Close()
		return nil, err
	}

	lifetime, cancel := context.WithCancel(ctx)

	done := make(chan struct{})
	slots := make(chan struct{}, MaxConcurrent)

	go func() {
		<-lifetime.Done()
		listener.Close()
	}()

	go func() {
		defer close(done)
		defer lock.Close()
		defer cancel()
		defer listener.Close()

		var workers sync.WaitGroup
		defer workers.Wait()

		for {
			conn, err := listener.AcceptUnix()

			if err != nil {
				return
			}

			if !rootPeer(conn) {
				conn.Close()
				continue
			}

			select {
			case slots <- struct{}{}:
			default:
				conn.Close()
				continue
			}

			workers.Add(1)

			go func(conn *net.UnixConn) {
				defer workers.Done()
				defer func() { <-slots }()

				handle(conn, provider)
			}(conn)
		}
	}()

	return func() {
		cancel()
		<-done
	}, nil
}
