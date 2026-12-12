package main

import (
	"fmt"
	"net"
	"strconv"
)

func checkInstallMultiPorts(tunnel int, ports []int) error {
	if err := validateMultiPorts(ports, tunnel); err != nil {
		return err
	}

	if err := checkQuickInstallPorts(tunnel, ports[0]); err != nil {
		return err
	}

	listeners := make([]net.Listener, 0, len(ports))

	defer func() {
		for _, listener := range listeners {
			listener.Close()
		}
	}()

	for _, port := range ports {
		listener, err := net.Listen(
			"tcp", net.JoinHostPort("", strconv.Itoa(port)),
		)
		if err != nil {
			return fmt.Errorf("public port %d unavailable: %w", port, err)
		}

		listeners = append(listeners, listener)
	}

	return nil
}
