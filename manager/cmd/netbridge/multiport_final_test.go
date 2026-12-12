package main

import (
	"net"
	"testing"
	"time"
)

func TestMultiPortFinalProductionEnrollment(t *testing.T) {
	p, ca, server, _, config := pairingTLSFixture(t)

	expected := multiPortPairingKey{
		Base:  p,
		Ports: []int{8443, 443, 2096},
	}

	auth, err := newMultiPortAuthorization(expected, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	installed := 0

	attempt := func(key multiPortPairingKey, success bool) {
		t.Helper()

		listener, err := net.ListenTCP(
			"tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)},
		)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()

		listener.SetDeadline(time.Now().Add(5 * time.Second))

		type result struct {
			consumed bool
			err      error
		}

		done := make(chan result, 1)

		go func() {
			raw, err := listener.Accept()
			if err != nil {
				done <- result{false, err}
				return
			}

			consumed, err := rc3ServeOne(
				raw, listener, config, auth, ca, server,
				func(cert []byte) error {
					installed++
					return nil
				},
			)

			done <- result{consumed, err}
		}()

		raw, err := net.DialTimeout(
			"tcp", listener.Addr().String(), 5*time.Second,
		)
		if err != nil {
			t.Fatal(err)
		}

		_, private, clientErr := multiPortEnrollmentExchange(raw, key)
		defer clear(private)

		select {
		case r := <-done:
			if success {
				if clientErr != nil || r.err != nil || !r.consumed {
					t.Fatalf("valid enrollment failed: %v / %v", clientErr, r.err)
				}
			} else {
				if clientErr == nil || r.err == nil || r.consumed {
					t.Fatal("invalid enrollment accepted")
				}
			}
		case <-time.After(20 * time.Second):
			t.Fatal("enrollment timed out")
		}
	}

	modified := expected
	modified.Ports = []int{8443, 443, 2053}
	attempt(modified, false)

	modified.Ports = []int{8443}
	attempt(modified, false)

	if installed != 0 {
		t.Fatal("installation callback ran before agreement")
	}

	attempt(expected, true)
	attempt(expected, false)

	if installed != 1 {
		t.Fatal("installation callback count mismatch")
	}
}

func TestMultiPortFinalInvalidAvailability(t *testing.T) {
	for _, ports := range [][]int{
		nil,
		{8443, 8443},
		{8443, 8080},
		{8443, 65536},
	} {
		if checkInstallMultiPorts(8080, ports) == nil {
			t.Fatal("invalid port list accepted")
		}
	}
}
