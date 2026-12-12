package main

import (
	"strings"
	"testing"
	"time"
)

func TestPairingRoundTrip(t *testing.T) {
	now := time.Now()

	p, err := newPairingKey(
		"192.0.2.10", 7070, 8443,
		strings.Repeat("a", 64), now,
	)
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := encodePairingKey(p, now)
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := decodePairingKey(encoded, now)
	if err != nil {
		t.Fatal(err)
	}

	if decoded != p {
		t.Fatal("pairing round trip mismatch")
	}
}

func TestPairingExpired(t *testing.T) {
	now := time.Now()

	p, err := newPairingKey(
		"192.0.2.10", 7070, 8443,
		strings.Repeat("a", 64), now,
	)
	if err != nil {
		t.Fatal(err)
	}

	key, err := encodePairingKey(p, now)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := decodePairingKey(
		key, now.Add(11*time.Minute),
	); err == nil {
		t.Fatal("expired key accepted")
	}
}

func TestPairingInvalidPorts(t *testing.T) {
	for _, ports := range [][2]int{
		{0, 8443},
		{7070, 7070},
		{65536, 8443},
		{7070, -1},
	} {
		_, err := newPairingKey(
			"192.0.2.10",
			ports[0], ports[1],
			strings.Repeat("a", 64),
			time.Now(),
		)
		if err == nil {
			t.Fatal("invalid ports accepted")
		}
	}
}

func TestPairingRandomTokens(t *testing.T) {
	now := time.Now()
	seen := make(map[string]bool)

	for i := 0; i < 128; i++ {
		p, err := newPairingKey(
			"192.0.2.10", 7070, 8443,
			strings.Repeat("a", 64), now,
		)
		if err != nil {
			t.Fatal(err)
		}
		if seen[p.Token] {
			t.Fatal("duplicate token")
		}
		seen[p.Token] = true
	}
}

func TestPairingMalformed(t *testing.T) {
	for _, key := range []string{
		"", "NBP1-", "INVALID",
		"NBP1-%%%%",
		strings.Repeat("a", 5000),
	} {
		if _, err := decodePairingKey(
			key, time.Now(),
		); err == nil {
			t.Fatal("malformed key accepted")
		}
	}
}

func TestPairingInvalidFingerprint(t *testing.T) {
	_, err := newPairingKey(
		"192.0.2.10", 7070, 8443,
		"invalid", time.Now(),
	)
	if err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
}
