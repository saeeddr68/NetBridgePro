package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const controlIPCDir = "/run/netbridge-control"

func controlIPCRootPeer(c *net.UnixConn) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}

	var cred *syscall.Ucred
	var socketErr error

	err = raw.Control(func(fd uintptr) {
		cred, socketErr = syscall.GetsockoptUcred(
			int(fd),
			syscall.SOL_SOCKET,
			syscall.SO_PEERCRED,
		)
	})

	if err != nil {
		return err
	}
	if socketErr != nil {
		return socketErr
	}
	if cred == nil || cred.Uid != 0 {
		return errors.New("IPC requires root peer")
	}

	return nil
}

type controlIPCPortHandler func(
	context.Context,
	controlIPCRequest,
) (*managedPortInventory, error)

func controlIPCHandle(
	c *net.UnixConn,
	role string,
	connected func() bool,
	ports ...controlIPCPortHandler,
) {
	defer c.Close()

	if controlIPCRootPeer(c) != nil {
		return
	}

	if c.SetDeadline(
		time.Now().Add(5*time.Second),
	) != nil {
		return
	}

	var req controlIPCRequest

	response := controlIPCResponse{
		Version: 1,
	}

	if err := controlIPCDecode(c, &req); err != nil {
		response.Error = "invalid IPC request"
	} else if err := controlIPCValidate(req); err != nil {
		response.Error = "unsupported IPC request"
	} else {
		response.Role = role
		response.Connected = connected()

		switch {
		case req.Action == "status":
			response.OK = true

		case role != "Client" && role != "Server":
			response.Error = "port management requires client role"

		case !response.Connected:
			response.Error = "control peer disconnected"

		case len(ports) != 1 || ports[0] == nil:
			response.Error = "port management unavailable"

		default:
			ctx, cancel := context.WithTimeout(
				context.Background(),
				4*time.Minute,
			)
			defer cancel()

			if err := c.SetDeadline(
				time.Now().Add(5 * time.Minute),
			); err != nil {
				return
			}

			inventory, err := ports[0](ctx, req)

			if err != nil {
				response.Error = "port operation failed"
			} else {
				response.OK = true
				response.Inventory = inventory
			}
		}
	}

	_ = json.NewEncoder(c).Encode(response)
}

func controlIPCStart(
	ctx context.Context,
	dir string,
	role string,
	connected func() bool,
	ports ...controlIPCPortHandler,
) (func(), error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("IPC requires root")
	}

	if role != "Server" && role != "Client" {
		return nil, errors.New("invalid IPC role")
	}

	if connected == nil {
		return nil, errors.New("missing IPC status provider")
	}

	if err := controlServiceDirectory(dir); err != nil {
		return nil, err
	}

	unlock, err := controlAcquireProcessLock(dir)
	if err != nil {
		return nil, err
	}

	path := filepath.Join(dir, "control.sock")

	if info, err := os.Lstat(path); err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)

		if !ok || stat.Uid != 0 ||
			info.Mode()&os.ModeSocket == 0 {
			unlock()
			return nil, errors.New("unsafe IPC socket")
		}

		probe, dialErr := net.DialTimeout(
			"unix", path, time.Second,
		)

		if dialErr == nil {
			probe.Close()
			unlock()
			return nil, errors.New("IPC already running")
		}

		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			unlock()
			return nil, dialErr
		}

		if err := os.Remove(path); err != nil {
			unlock()
			return nil, err
		}

	} else if !os.IsNotExist(err) {
		unlock()
		return nil, err
	}

	listener, err := net.ListenUnix(
		"unix",
		&net.UnixAddr{Name: path, Net: "unix"},
	)

	if err != nil {
		unlock()
		return nil, err
	}

	listener.SetUnlinkOnClose(true)

	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		unlock()
		return nil, err
	}

	done := make(chan struct{})
	slots := make(chan struct{}, 8)

	go func() {
		defer close(done)

		var workers sync.WaitGroup
		defer workers.Wait()

		for {
			c, err := listener.AcceptUnix()
			if err != nil {
				return
			}

			select {
			case slots <- struct{}{}:
				workers.Add(1)

				go func(conn *net.UnixConn) {
					defer workers.Done()
					defer func() { <-slots }()

					controlIPCHandle(
						conn, role, connected, ports...,
					)
				}(c)

			default:
				c.Close()
			}
		}
	}()

	stopContext := context.AfterFunc(ctx, func() {
		listener.Close()
	})

	var once sync.Once

	return func() {
		once.Do(func() {
			stopContext()
			listener.Close()
			<-done
			unlock()
		})
	}, nil
}

func controlIPCQuery(
	ctx context.Context,
	path string,
	requests ...controlIPCRequest,
) (controlIPCResponse, error) {
	var response controlIPCResponse

	if os.Geteuid() != 0 {
		return response, errors.New("root required")
	}

	if err := controlServicePrivatePath(
		filepath.Dir(path), true,
	); err != nil {
		return response, err
	}

	dialer := net.Dialer{
		Timeout: 3 * time.Second,
	}

	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return response, err
	}
	defer conn.Close()

	c, ok := conn.(*net.UnixConn)
	if !ok {
		return response, errors.New("invalid IPC connection")
	}

	if err := controlIPCRootPeer(c); err != nil {
		return response, err
	}

	if err := c.SetDeadline(
		time.Now().Add(5 * time.Second),
	); err != nil {
		return response, err
	}

	stop := context.AfterFunc(ctx, func() {
		c.Close()
	})
	defer stop()

	req := controlIPCRequest{
		Version: 1,
		Action:  "status",
	}

	if len(requests) > 1 {
		return response, errors.New("too many requests")
	}

	if len(requests) == 1 {
		req = requests[0]

		if err := controlIPCValidate(req); err != nil {
			return response, err
		}

		if err := c.SetDeadline(
			time.Now().Add(5 * time.Minute),
		); err != nil {
			return response, err
		}
	}

	if err := json.NewEncoder(c).Encode(req); err != nil {
		return response, err
	}

	if err := c.CloseWrite(); err != nil {
		return response, err
	}

	if err := controlIPCDecode(c, &response); err != nil {
		return response, err
	}

	if response.Version != 1 || !response.OK {
		return response, errors.New("IPC status rejected")
	}

	if response.Role != "Server" &&
		response.Role != "Client" {
		return response, errors.New("invalid IPC role")
	}

	return response, nil
}

func runControlIPCCommand(args []string) int {
	req, err := livePortCLIRequest(args)
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 2
	}

	timeout := 8 * time.Second

	if req.Action != "status" {
		timeout = 5 * time.Minute
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), timeout,
	)
	defer cancel()

	response, err := controlIPCQuery(
		ctx,
		filepath.Join(controlIPCDir, "control.sock"),
		req,
	)

	if err != nil {
		os.Stderr.WriteString(
			"Control IPC failed: " + err.Error() + "\n",
		)
		return 1
	}

	if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
		return 1
	}

	return 0
}
