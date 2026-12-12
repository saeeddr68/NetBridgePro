package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	controlServicePKI   = "/etc/netbridge-control"
	controlServiceState = "/var/lib/netbridge-control"
)

type controlServiceSettings struct {
	role       string
	address    string
	serverName string
}

func parseControlServiceSettings(
	args []string,
) (controlServiceSettings, error) {
	var result controlServiceSettings

	if len(args) != 2 {
		return result, errors.New(
			"usage: control-service server|client IP:PORT",
		)
	}

	host, port, err := net.SplitHostPort(args[1])

	if err != nil {
		return result, errors.New("invalid address")
	}

	ip := net.ParseIP(host)
	number, err := strconv.Atoi(port)

	if ip == nil ||
		ip.IsUnspecified() ||
		ip.IsMulticast() ||
		err != nil ||
		number < 1024 ||
		number > 65535 {
		return result, errors.New("invalid control endpoint")
	}

	switch args[0] {
	case "server":
		result.role = "Server"

	case "client":
		result.role = "Client"
		result.serverName = ip.String()

	default:
		return result, errors.New("invalid control role")
	}

	result.address = net.JoinHostPort(
		ip.String(), strconv.Itoa(number),
	)

	return result, nil
}

func controlServicePrivatePath(
	path string,
	directory bool,
) error {
	if err := controlRuntimeTrustedParents(path); err != nil {
		return err
	}

	if err := controlRuntimeTrustedPath(
		path, directory,
	); err != nil {
		return err
	}

	info, err := os.Lstat(path)

	if err != nil {
		return err
	}

	if info.Mode().Perm()&0077 != 0 {
		return errors.New("control path is not private")
	}

	return nil
}

func controlServiceLoadTLS(
	directory string,
	settings controlServiceSettings,
) (*tls.Config, error) {
	if err := controlServicePrivatePath(
		directory, true,
	); err != nil {
		return nil, err
	}

	for _, name := range []string{
		"ca.crt", "node.crt",
		"node.key", "peer.sha256",
	} {
		path := filepath.Join(directory, name)

		if err := controlServicePrivatePath(
			path, false,
		); err != nil {
			return nil, err
		}

		info, err := os.Lstat(path)

		if err != nil {
			return nil, err
		}

		if info.Size() < 1 ||
			info.Size() > 65536 {
			return nil, errors.New(
				"invalid control credential size",
			)
		}
	}

	cert, err := tls.LoadX509KeyPair(
		filepath.Join(directory, "node.crt"),
		filepath.Join(directory, "node.key"),
	)
	if err != nil {
		return nil, err
	}

	ca, err := os.ReadFile(
		filepath.Join(directory, "ca.crt"),
	)
	if err != nil {
		return nil, err
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid control CA")
	}

	pinText, err := os.ReadFile(
		filepath.Join(directory, "peer.sha256"),
	)
	if err != nil {
		return nil, err
	}

	decoded, err := hex.DecodeString(
		strings.TrimSpace(string(pinText)),
	)

	if err != nil || len(decoded) != 32 {
		return nil, errors.New("invalid peer pin")
	}

	var pin [32]byte
	copy(pin[:], decoded)

	return controlTransportTLS(
		cert,
		roots,
		pin,
		settings.role == "Server",
		settings.serverName,
	)
}

func controlServiceDirectory(
	path string,
) error {
	if err := controlRuntimeTrustedParents(path); err != nil {
		return err
	}

	err := os.Mkdir(path, 0700)

	if err != nil && !os.IsExist(err) {
		return err
	}

	return controlServicePrivatePath(path, true)
}

func runControlServiceLinux(
	ctx context.Context,
	settings controlServiceSettings,
) error {
	if os.Geteuid() != 0 {
		return errors.New("control service requires root")
	}

	config, err := controlConfigRead(
		controlNativeConfig,
		managedMaxConfigSize,
	)
	if err != nil {
		return err
	}

	inventory, err := parseManagedPorts(config)

	if err != nil {
		return err
	}

	if inventory.Role != settings.role {
		return errors.New(
			"control role differs from tunnel role",
		)
	}

	tlsConfig, err := controlServiceLoadTLS(
		controlServicePKI, settings,
	)
	if err != nil {
		return err
	}

	if err := controlServiceDirectory(
		controlServiceState,
	); err != nil {
		return err
	}

	// Keep transaction state and coordinator state separate.
	participantDir := filepath.Join(
		controlServiceState, "participant",
	)

	if err := controlServiceDirectory(
		participantDir,
	); err != nil {
		return err
	}

	backend, err := newNativeControlConfigBackend(
		participantDir,
	)
	if err != nil {
		return err
	}

	participant, err := newDurableControlParticipant(
		participantDir,
		settings.role,
		backend,
	)
	if err != nil {
		return err
	}

	supervisor := newControlSessionSupervisor()
	defer supervisor.Close()

	handler := controlAuthorizeRemote(
		settings.role,
		controlParticipantHandler(participant),
	)

	if settings.role == "Server" {
		originalHandler := handler

		handler = func(
			ctx context.Context,
			req controlTransportRequest,
		) error {
			if req.Action != "ports-read" {
				return originalHandler(ctx, req)
			}

			if err := controlTransportValidate(req); err != nil {
				return err
			}

			data, err := livePortReadNativeConfig("Server")
			if err != nil {
				return err
			}

			return controlSetResponseData(ctx, data)
		}

		stopIPC, err := controlIPCStart(
			ctx,
			controlIPCDir,
			settings.role,
			supervisor.Connected,
			portProxyForward(supervisor),
		)
		if err != nil {
			return err
		}
		defer stopIPC()

		listener, err := net.Listen(
			"tcp", settings.address,
		)
		if err != nil {
			return err
		}
		defer listener.Close()

		fmt.Println("CONTROL SERVER LISTENING")

		return controlServeListener(
			ctx,
			listener,
			tlsConfig,
			handler,
			supervisor,
		)
	}

	coordinatorDir := filepath.Join(
		controlServiceState, "coordinator",
	)

	if err := controlServiceDirectory(
		coordinatorDir,
	); err != nil {
		return err
	}

	coordinator := &controlDecisionCoordinator{
		dir: coordinatorDir,
	}

	reader := livePortNativePairReader(supervisor)

	executor, err := newLivePortNativeExecutor(
		coordinator,
		supervisor,
		participant,
		reader,
	)
	if err != nil {
		return err
	}

	ports, err := newLivePortCoordinator(
		reader,
		executor,
	)
	if err != nil {
		return err
	}

	portHandler := func(
		requestCtx context.Context, req controlIPCRequest,
	) (*managedPortInventory, error) {
		return servePortProxy(requestCtx, req, ports)
	}
	handler = portProxyClientHandler(handler, portHandler)

	stopIPC, err := controlIPCStart(
		ctx,
		controlIPCDir,
		settings.role,
		supervisor.Connected,
		func(
			requestCtx context.Context,
			req controlIPCRequest,
		) (*managedPortInventory, error) {
			operationCtx, cancel := context.WithCancel(requestCtx)
			defer cancel()

			stop := context.AfterFunc(ctx, cancel)
			defer stop()

			if req.Action == "ports-change" {
				if req.Port == nil {
					return nil, errors.New("missing port request")
				}

				if err := ports.Apply(
					operationCtx, *req.Port,
				); err != nil {
					return nil, err
				}

				return nil, nil
			}

			if req.Action != "ports-list" {
				return nil, errors.New("invalid port action")
			}

			inventory, err := ports.Inventory(operationCtx)
			if err != nil {
				return nil, err
			}

			return &inventory, nil
		},
	)
	if err != nil {
		return err
	}
	defer stopIPC()

	recovery, err := newControlCoordinatorRecovery(
		coordinator,
		supervisor,
		participant,
		5*time.Second,
		2*time.Minute,
	)
	if err != nil {
		return err
	}

	dial, err := controlSessionTCPDial(
		settings.address,
		tlsConfig,
		handler,
	)
	if err != nil {
		return err
	}

	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan error, 2)

	go func() {
		results <- supervisor.Run(
			lifetime,
			dial,
			time.Second,
			30*time.Second,
		)
	}()

	go func() {
		results <- recovery.Run(lifetime)
	}()

	fmt.Println("CONTROL CLIENT SUPERVISOR STARTED")

	first := <-results

	cancel()
	supervisor.Close()

	second := <-results

	if ctx.Err() != nil {
		return ctx.Err()
	}

	return errors.Join(first, second)
}

func runControlServiceCommand(args []string) int {
	settings, err := parseControlServiceSettings(args)

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}

	ctx, cancel := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer cancel()

	err = runControlServiceLinux(ctx, settings)

	if errors.Is(err, context.Canceled) {
		return 0
	}

	if err != nil {
		fmt.Fprintln(
			os.Stderr,
			"control service failed:",
			err,
		)
		return 1
	}

	return 0
}
