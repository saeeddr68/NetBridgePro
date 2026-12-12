package main

import (
	"net"
	"strings"
	"testing"
)

func quickTestListener(
	t *testing.T,
) (net.Listener, int) {
	t.Helper()

	listener, err := net.Listen("tcp", ":0")

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		listener.Close()
	})

	return listener,
		listener.Addr().(*net.TCPAddr).Port
}

func TestQuickPortsInvalid(t *testing.T) {
	for _, pair := range [][2]int{
		{0, 8443},
		{7070, 0},
		{-1, 8443},
		{7070, 65536},
		{7070, 7070},
	} {
		if err := checkQuickInstallPorts(
			pair[0], pair[1],
		); err == nil {
			t.Fatalf("invalid ports accepted: %v", pair)
		}
	}
}

func TestQuickPortsTunnelOccupied(t *testing.T) {
	_, occupied := quickTestListener(t)

	available, port := quickTestListener(t)
	available.Close()

	err := checkQuickInstallPorts(
		occupied, port,
	)

	if err == nil ||
		!strings.Contains(err.Error(), "cannot be used") {
		t.Fatal("occupied tunnel port accepted")
	}
}

func TestQuickPortsPublicOccupied(t *testing.T) {
	_, occupied := quickTestListener(t)

	available, port := quickTestListener(t)
	available.Close()

	err := checkQuickInstallPorts(
		port, occupied,
	)

	if err == nil {
		t.Fatal("occupied public port accepted")
	}
}

func TestQuickPortsAvailable(t *testing.T) {
	first, firstPort := quickTestListener(t)
	second, secondPort := quickTestListener(t)

	first.Close()
	second.Close()

	if err := checkQuickInstallPorts(
		firstPort, secondPort,
	); err != nil {
		t.Fatal(err)
	}

	// A second check confirms that temporary
	// listeners were released.
	if err := checkQuickInstallPorts(
		firstPort, secondPort,
	); err != nil {
		t.Fatalf("listeners retained: %v", err)
	}
}

func TestQuickPortsFailureCleanup(t *testing.T) {
	_, occupied := quickTestListener(t)

	available, port := quickTestListener(t)
	available.Close()

	if err := checkQuickInstallPorts(
		port, occupied,
	); err == nil {
		t.Fatal("occupied port accepted")
	}

	listener, err := net.Listen(
		"tcp",
		available.Addr().String(),
	)

	if err != nil {
		t.Fatalf("temporary listener leaked: %v", err)
	}

	listener.Close()
}
