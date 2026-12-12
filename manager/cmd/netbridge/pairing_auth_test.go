package main

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func pairingAuthFixture(t *testing.T) (
	pairingKey,
	*pairingAuthorization,
	time.Time,
) {
	t.Helper()

	now := time.Now()

	p, err := newPairingKey(
		"192.0.2.10", 7070, 8443,
		strings.Repeat("a", 64), now,
	)
	if err != nil {
		t.Fatal(err)
	}

	a, err := newPairingAuthorization(p, now)
	if err != nil {
		t.Fatal(err)
	}

	return p, a, now
}

func TestPairingAuthorizationSingleUse(t *testing.T) {
	p, a, now := pairingAuthFixture(t)

	if err := a.consume(p.Token, now); err != nil {
		t.Fatal(err)
	}

	if err := a.consume(p.Token, now); err == nil {
		t.Fatal("replayed token accepted")
	}
}

func TestPairingAuthorizationWrongToken(t *testing.T) {
	p, a, now := pairingAuthFixture(t)
	other, _, _ := pairingAuthFixture(t)

	if err := a.consume(other.Token, now); err == nil {
		t.Fatal("wrong token accepted")
	}

	if err := a.consume(p.Token, now); err != nil {
		t.Fatal("valid token rejected")
	}
}

func TestPairingAuthorizationExpired(t *testing.T) {
	p, a, now := pairingAuthFixture(t)

	if err := a.consume(
		p.Token, now.Add(11*time.Minute),
	); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestPairingAuthorizationRevoked(t *testing.T) {
	p, a, now := pairingAuthFixture(t)

	a.revoke()

	if err := a.consume(p.Token, now); err == nil {
		t.Fatal("revoked token accepted")
	}
}

func TestPairingAuthorizationConcurrent(t *testing.T) {
	p, a, now := pairingAuthFixture(t)

	var wg sync.WaitGroup
	var accepted atomic.Int32

	for i := 0; i < 128; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if a.consume(p.Token, now) == nil {
				accepted.Add(1)
			}
		}()
	}

	wg.Wait()

	if accepted.Load() != 1 {
		t.Fatalf(
			"expected one acceptance, got %d",
			accepted.Load(),
		)
	}
}
