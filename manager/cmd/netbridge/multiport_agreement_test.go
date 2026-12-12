package main

import (
	"testing"
	"time"
)

func TestMultiPortAgreementExact(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443, 2096},
	}

	a, err := newMultiPortAgreement(p, now)
	if err != nil {
		t.Fatal(err)
	}

	if err := a.verify(
		[]int{8443, 443, 2096}, 8080,
	); err != nil {
		t.Fatal(err)
	}
}

func TestMultiPortAgreementRejected(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443, 2096},
	}

	a, err := newMultiPortAgreement(p, now)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		ports  []int
		tunnel int
	}{
		{"changed", []int{8443, 443, 2053}, 8080},
		{"removed", []int{8443, 443}, 8080},
		{"added", []int{8443, 443, 2096, 2053}, 8080},
		{"reordered", []int{8443, 2096, 443}, 8080},
		{"downgrade", []int{8443}, 8080},
		{"duplicate", []int{8443, 443, 443}, 8080},
		{"conflict", []int{8443, 8080}, 8080},
		{"empty", nil, 8080},
		{"tunnel_changed", []int{8443, 443, 2096}, 7070},
		{"invalid_tunnel", []int{8443}, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if a.verify(tc.ports, tc.tunnel) == nil {
				t.Fatal("invalid agreement accepted")
			}
		})
	}
}

func TestMultiPortAgreementImmutable(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443},
	}

	a, err := newMultiPortAgreement(p, now)
	if err != nil {
		t.Fatal(err)
	}

	p.Ports[1] = 2096

	if a.verify(p.Ports, 8080) == nil {
		t.Fatal("agreement changed through input slice")
	}

	if err := a.verify(
		[]int{8443, 443}, 8080,
	); err != nil {
		t.Fatal(err)
	}
}

func TestMultiPortAgreementLegacy(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443},
	}

	a, err := newMultiPortAgreement(p, now)
	if err != nil {
		t.Fatal(err)
	}

	if err := a.verify(
		[]int{8443}, 8080,
	); err != nil {
		t.Fatal(err)
	}

	if a.verify([]int{8443, 443}, 8080) == nil {
		t.Fatal("legacy agreement expanded")
	}
}

func TestMultiPortAgreementMaximum(t *testing.T) {
	now := time.Now()

	ports := make([]int, multiPortLimit)
	ports[0] = 8443

	for i := 1; i < len(ports); i++ {
		ports[i] = 10000 + i
	}

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: ports,
	}

	a, err := newMultiPortAgreement(p, now)
	if err != nil {
		t.Fatal(err)
	}

	if err := a.verify(ports, 8080); err != nil {
		t.Fatal(err)
	}

	ports[len(ports)-1] = 60000

	if a.verify(ports, 8080) == nil {
		t.Fatal("last port mutation accepted")
	}
}

func TestMultiPortAgreementExpired(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443},
	}

	if _, err := newMultiPortAgreement(
		p, now.Add(pairingTTL+time.Second),
	); err == nil {
		t.Fatal("expired agreement accepted")
	}

	var a *multiPortAgreement

	if a.verify(p.Ports, 8080) == nil {
		t.Fatal("nil agreement accepted")
	}
}
