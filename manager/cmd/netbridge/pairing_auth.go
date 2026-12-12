package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"sync"
	"time"
)

type pairingAuthorization struct {
	agreement *multiPortAgreement
	mu        sync.Mutex
	digest    [32]byte
	expires   time.Time
	consumed  bool
}

func pairingTokenDigest(token string) ([32]byte, error) {
	var zero [32]byte

	if len(token) != 43 {
		return zero, fmt.Errorf("pairing authorization rejected")
	}

	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return zero, fmt.Errorf("pairing authorization rejected")
	}

	defer clear(raw)

	return sha256.Sum256(raw), nil
}

func newPairingAuthorization(
	p pairingKey,
	now time.Time,
) (*pairingAuthorization, error) {

	if err := p.validate(now); err != nil {
		return nil, err
	}

	digest, err := pairingTokenDigest(p.Token)
	if err != nil {
		return nil, err
	}

	return &pairingAuthorization{
		digest:  digest,
		expires: time.Unix(p.Expires, 0),
	}, nil
}

func (a *pairingAuthorization) consume(
	token string,
	now time.Time,
) error {
	return a.consumeAgreement(token, "", now)
}

func (a *pairingAuthorization) consumeAgreement(
	token string,
	agreement string,
	now time.Time,
) error {

	if a == nil {
		return fmt.Errorf("pairing authorization rejected")
	}

	digest, err := pairingTokenDigest(token)
	if err != nil {
		return err
	}

	defer clear(digest[:])

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.consumed || !now.Before(a.expires) {
		return fmt.Errorf("pairing authorization rejected")
	}

	if err := verifyEnrollmentAgreement(
		a.agreement, agreement,
	); err != nil {
		return err
	}

	if subtle.ConstantTimeCompare(
		a.digest[:], digest[:],
	) != 1 {
		return fmt.Errorf("pairing authorization rejected")
	}

	a.consumed = true
	clear(a.digest[:])

	return nil
}

func (a *pairingAuthorization) revoke() {
	if a == nil {
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.consumed = true
	clear(a.digest[:])
}
