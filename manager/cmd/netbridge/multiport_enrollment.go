package main

import (
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"time"
)

func enrollmentAgreementText(
	a *multiPortAgreement,
) string {
	if a == nil {
		return ""
	}

	return hex.EncodeToString(a.digest[:])
}

func verifyEnrollmentAgreement(
	expected *multiPortAgreement,
	received string,
) error {
	reject := fmt.Errorf("port agreement rejected")

	if expected == nil {
		if received != "" {
			return reject
		}
		return nil
	}

	if len(received) != 64 {
		return reject
	}

	raw, err := hex.DecodeString(received)
	if err != nil || len(raw) != 32 {
		return reject
	}
	defer clear(raw)

	if hex.EncodeToString(raw) != received {
		return reject
	}

	if subtle.ConstantTimeCompare(
		expected.digest[:], raw,
	) != 1 {
		return reject
	}

	return nil
}

func newMultiPortAuthorization(
	p multiPortPairingKey,
	now time.Time,
) (*pairingAuthorization, error) {
	if err := p.validate(now); err != nil {
		return nil, err
	}

	auth, err := newPairingAuthorization(
		p.Base, now,
	)
	if err != nil {
		return nil, err
	}

	if len(p.Ports) > 1 {
		auth.agreement, err = newMultiPortAgreement(
			p, now,
		)
		if err != nil {
			auth.revoke()
			return nil, err
		}
	}

	return auth, nil
}

func multiPortEnrollmentExchange(
	raw net.Conn,
	p multiPortPairingKey,
) (
	pairingEnrollmentResponse,
	[]byte,
	error,
) {
	var zero pairingEnrollmentResponse

	now := time.Now()

	if err := p.validate(now); err != nil {
		raw.Close()
		return zero, nil, err
	}

	var agreement *multiPortAgreement

	if len(p.Ports) > 1 {
		var err error

		agreement, err = newMultiPortAgreement(
			p, now,
		)
		if err != nil {
			raw.Close()
			return zero, nil, err
		}
	}

	return pairingExchangeAgreement(
		raw, p.Base, agreement,
	)
}

func multiPortEnrollmentDial(
	p multiPortPairingKey,
) (
	pairingEnrollmentResponse,
	[]byte,
	error,
) {
	var zero pairingEnrollmentResponse

	if err := p.validate(time.Now()); err != nil {
		return zero, nil, err
	}

	timeout := time.Until(
		time.Unix(p.Base.Expires, 0),
	)

	if timeout > pairingNetworkTimeout {
		timeout = pairingNetworkTimeout
	}

	if timeout <= 0 {
		return zero, nil, fmt.Errorf("pairing expired")
	}

	address := net.JoinHostPort(
		p.Base.IP,
		strconv.Itoa(p.Base.TunnelPort),
	)

	raw, err := net.DialTimeout(
		"tcp", address, timeout,
	)
	if err != nil {
		return zero, nil, err
	}

	return multiPortEnrollmentExchange(raw, p)
}
