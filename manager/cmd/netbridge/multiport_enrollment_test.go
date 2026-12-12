package main

import (
	"crypto/tls"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMultiPortEnrollmentLoopback(t *testing.T) {
	p, ca, server, _, config :=
		pairingTLSFixture(t)

	expected := multiPortPairingKey{
		Base:  p,
		Ports: []int{8443, 443, 2096},
	}

	auth, err := newMultiPortAuthorization(
		expected, time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}

	attempt := func(
		client multiPortPairingKey,
		wantSuccess bool,
	) {
		t.Helper()

		listener, err := net.Listen(
			"tcp", "127.0.0.1:0",
		)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()

		tcp := listener.(*net.TCPListener)
		if err := tcp.SetDeadline(
			time.Now().Add(5 * time.Second),
		); err != nil {
			t.Fatal(err)
		}

		done := make(chan error, 1)

		go func() {
			raw, err := listener.Accept()
			if err != nil {
				done <- err
				return
			}

			_, err = pairingHandleEnrollment(
				raw, config, auth, ca, server,
			)
			done <- err
		}()

		raw, err := net.DialTimeout(
			"tcp", listener.Addr().String(),
			5*time.Second,
		)
		if err != nil {
			t.Fatal(err)
		}

		response, private, clientErr :=
			multiPortEnrollmentExchange(raw, client)

		defer clear(private)

		var serverErr error

		select {
		case serverErr = <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("server enrollment timed out")
		}

		if wantSuccess {
			if clientErr != nil || serverErr != nil {
				t.Fatalf(
					"enrollment failed: client=%v server=%v",
					clientErr, serverErr,
				)
			}

			if _, err := tls.X509KeyPair(
				response.Certificate, private,
			); err != nil {
				t.Fatal(err)
			}
		} else {
			if clientErr == nil || serverErr == nil {
				t.Fatal("invalid enrollment accepted")
			}

			if len(private) != 0 {
				t.Fatal("private key returned on failure")
			}
		}
	}

	cases := []struct {
		name  string
		ports []int
	}{
		{"changed", []int{8443, 443, 2053}},
		{"removed", []int{8443, 443}},
		{"added", []int{8443, 443, 2096, 2053}},
		{"reordered", []int{8443, 2096, 443}},
		{"downgrade", []int{8443}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			modified := expected
			modified.Ports = tc.ports
			attempt(modified, false)
		})
	}

	t.Run("wrong_token", func(t *testing.T) {
		modified := expected

		other, err := newPairingKey(
			p.IP, p.TunnelPort, p.ConfigPort,
			p.Fingerprint, time.Now(),
		)
		if err != nil {
			t.Fatal(err)
		}

		modified.Base.Token = other.Token
		attempt(modified, false)
	})

	t.Run("valid_after_rejections", func(t *testing.T) {
		attempt(expected, true)
	})

	t.Run("replay", func(t *testing.T) {
		attempt(expected, false)
	})
}

func TestMultiPortEnrollmentResponseAgreement(t *testing.T) {
	p := testMultiPortPairingBase(
		t, "192.0.2.10", time.Now(),
	)

	key := multiPortPairingKey{
		Base:  p,
		Ports: []int{8443, 443},
	}

	a, err := newMultiPortAgreement(
		key, time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}

	valid := enrollmentAgreementText(a)

	if err := verifyEnrollmentAgreement(
		a, valid,
	); err != nil {
		t.Fatal(err)
	}

	for _, value := range []string{
		"",
		strings.Repeat("0", 64),
		strings.Repeat("z", 64),
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
	} {
		if verifyEnrollmentAgreement(a, value) == nil {
			t.Fatal("invalid response agreement accepted")
		}
	}

	if verifyEnrollmentAgreement(nil, valid) == nil {
		t.Fatal("legacy enrollment accepted extension")
	}

	if err := verifyEnrollmentAgreement(nil, ""); err != nil {
		t.Fatal(err)
	}
}

func TestMultiPortEnrollmentConcurrentToken(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443},
	}

	auth, err := newMultiPortAuthorization(p, now)
	if err != nil {
		t.Fatal(err)
	}

	agreement := enrollmentAgreementText(
		auth.agreement,
	)

	var accepted atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < 128; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if auth.consumeAgreement(
				p.Base.Token, agreement, time.Now(),
			) == nil {
				accepted.Add(1)
			}
		}()
	}

	wg.Wait()

	if accepted.Load() != 1 {
		t.Fatalf(
			"expected one accepted token, got %d",
			accepted.Load(),
		)
	}
}

func TestMultiPortEnrollmentLegacyAuthorization(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443},
	}

	auth, err := newMultiPortAuthorization(p, now)
	if err != nil {
		t.Fatal(err)
	}

	if auth.agreement != nil {
		t.Fatal("legacy authorization changed")
	}

	if err := auth.consume(
		p.Base.Token, now,
	); err != nil {
		t.Fatal(err)
	}

	if auth.consume(p.Base.Token, now) == nil {
		t.Fatal("legacy replay accepted")
	}
}
