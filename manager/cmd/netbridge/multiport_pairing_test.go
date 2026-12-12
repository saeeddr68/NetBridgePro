package main

import (
	"encoding/base64"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testMultiPortPairingBase(
	t *testing.T,
	ip string,
	now time.Time,
) pairingKey {
	t.Helper()

	p, err := newPairingKey(
		ip, 8080, 8443,
		strings.Repeat("a", 64),
		now,
	)

	if err != nil {
		t.Fatal(err)
	}

	return p
}

func TestMultiPortPairingRoundTrip(t *testing.T) {
	now := time.Now()

	maximum := make([]int, multiPortLimit)
	maximum[0] = 8443

	for i := 1; i < len(maximum); i++ {
		maximum[i] = 10000 + i
	}

	for _, ip := range []string{
		"192.0.2.10",
		"2001:db8::10",
	} {
		base := testMultiPortPairingBase(t, ip, now)

		for _, ports := range [][]int{
			{8443},
			{8443, 443, 2096, 2053},
			maximum,
		} {
			want := multiPortPairingKey{
				Base:  base,
				Ports: ports,
			}

			encoded, err := encodeMultiPortPairing(
				want, now,
			)
			if err != nil {
				t.Fatal(err)
			}

			if len(ports) == 1 {
				if !strings.HasPrefix(encoded, "NBP2-") {
					t.Fatal("single-port compatibility lost")
				}
			} else if !strings.HasPrefix(encoded, "NBP3-") {
				t.Fatal("wrong multiport format")
			}

			got, err := decodeMultiPortPairing(
				encoded, now,
			)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatal("pairing round trip mismatch")
			}
		}
	}
}

func TestMultiPortPairingLegacy(t *testing.T) {
	now := time.Now()

	base := testMultiPortPairingBase(
		t, "192.0.2.10", now,
	)

	legacy, err := encodePairingKey(base, now)
	if err != nil {
		t.Fatal(err)
	}

	compact, err := compactPairingEncode(base, now)
	if err != nil {
		t.Fatal(err)
	}

	for _, value := range []string{legacy, compact} {
		got, err := decodeMultiPortPairing(value, now)

		if err != nil {
			t.Fatal(err)
		}

		if !reflect.DeepEqual(got.Base, base) ||
			!reflect.DeepEqual(got.Ports, []int{8443}) {
			t.Fatal("legacy compatibility failed")
		}
	}
}

func TestMultiPortPairingInvalidLists(t *testing.T) {
	now := time.Now()

	base := testMultiPortPairingBase(
		t, "192.0.2.10", now,
	)

	for _, ports := range [][]int{
		nil,
		{},
		{8443, 8443},
		{8443, 8080},
		{8443, 0},
		{8443, 65536},
		{443, 2096},
	} {
		p := multiPortPairingKey{
			Base:  base,
			Ports: ports,
		}

		if _, err := encodeMultiPortPairing(
			p, now,
		); err == nil {
			t.Fatal("invalid port list accepted")
		}
	}
}

func TestMultiPortPairingExpired(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443},
	}

	encoded, err := encodeMultiPortPairing(p, now)
	if err != nil {
		t.Fatal(err)
	}

	expired := now.Add(pairingTTL + time.Second)

	if _, err := decodeMultiPortPairing(
		encoded, expired,
	); err == nil {
		t.Fatal("expired key accepted")
	}

	if _, err := encodeMultiPortPairing(
		p, expired,
	); err == nil {
		t.Fatal("expired key encoded")
	}
}

func TestMultiPortPairingMalformed(t *testing.T) {
	now := time.Now()

	p := multiPortPairingKey{
		Base: testMultiPortPairingBase(
			t, "192.0.2.10", now,
		),
		Ports: []int{8443, 443, 2096},
	}

	encoded, err := encodeMultiPortPairing(p, now)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := base64.RawURLEncoding.DecodeString(
		strings.TrimPrefix(
			encoded, multiPortPairingPrefix,
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	wrap := func(data []byte) string {
		return multiPortPairingPrefix +
			base64.RawURLEncoding.EncodeToString(data)
	}

	cases := []string{
		"",
		"NBP3-",
		"NBP3-!",
		"NBP3-" + strings.Repeat("A", 1025),
		wrap(raw[:len(raw)-1]),
		wrap(append(append([]byte(nil), raw...), 0)),
	}

	// Invalid base size.
	modified := append([]byte(nil), raw...)
	modified[0] = 0
	cases = append(cases, wrap(modified))

	countOffset := 1 + int(raw[0])
	portsOffset := countOffset + 2

	// Excessive count.
	modified = append([]byte(nil), raw...)
	binary.BigEndian.PutUint16(
		modified[countOffset:], 257,
	)
	cases = append(cases, wrap(modified))

	// Duplicate port.
	modified = append([]byte(nil), raw...)
	binary.BigEndian.PutUint16(
		modified[portsOffset+2:], 8443,
	)
	cases = append(cases, wrap(modified))

	// Tunnel port conflict.
	modified = append([]byte(nil), raw...)
	binary.BigEndian.PutUint16(
		modified[portsOffset+2:], 8080,
	)
	cases = append(cases, wrap(modified))

	// Primary port mismatch.
	modified = append([]byte(nil), raw...)
	binary.BigEndian.PutUint16(
		modified[portsOffset:], 12345,
	)
	cases = append(cases, wrap(modified))

	for _, value := range cases {
		if _, err := decodeMultiPortPairing(
			value, now,
		); err == nil {
			t.Fatal("malformed pairing accepted")
		}
	}
}
