package main

import (
	"fmt"
	"net"
	"strconv"
)

func checkQuickInstallPorts(
	tunnelPort, publicPort int,
) error {
	if tunnelPort < 1 || tunnelPort > 65535 ||
		publicPort < 1 || publicPort > 65535 {
		return fmt.Errorf("invalid installation port")
	}

	if tunnelPort == publicPort {
		return fmt.Errorf(
			"tunnel and public ports must be different",
		)
	}

	listeners := make([]net.Listener, 0, 2)

	defer func() {
		for _, listener := range listeners {
			listener.Close()
		}
	}()

	for _, port := range []int{
		tunnelPort, publicPort,
	} {
		address := net.JoinHostPort(
			"", strconv.Itoa(port),
		)

		listener, err := net.Listen(
			"tcp", address,
		)

		if err != nil {
			return fmt.Errorf(
				"TCP port %d cannot be used: %w",
				port, err,
			)
		}

		listeners = append(
			listeners, listener,
		)
	}

	return nil
}
