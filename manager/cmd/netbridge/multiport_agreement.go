package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"time"
)

type multiPortAgreement struct {
	digest [32]byte
}

func multiPortAgreementDigest(
	ports []int,
	tunnelPort int,
) ([32]byte, error) {
	var zero [32]byte

	if tunnelPort < 1 || tunnelPort > 65535 {
		return zero, fmt.Errorf("invalid tunnel port")
	}

	if err := validateMultiPorts(
		ports, tunnelPort,
	); err != nil {
		return zero, err
	}

	const domain = "NetBridge/NBP3/PortAgreement/v1"

	data := make([]byte, len(domain)+4+2*len(ports))
	copy(data, domain)

	offset := len(domain)

	binary.BigEndian.PutUint16(
		data[offset:], uint16(tunnelPort),
	)

	binary.BigEndian.PutUint16(
		data[offset+2:], uint16(len(ports)),
	)

	offset += 4

	for _, port := range ports {
		binary.BigEndian.PutUint16(
			data[offset:], uint16(port),
		)
		offset += 2
	}

	return sha256.Sum256(data), nil
}

func newMultiPortAgreement(
	p multiPortPairingKey,
	now time.Time,
) (*multiPortAgreement, error) {
	if err := p.validate(now); err != nil {
		return nil, err
	}

	digest, err := multiPortAgreementDigest(
		p.Ports, p.Base.TunnelPort,
	)
	if err != nil {
		return nil, err
	}

	return &multiPortAgreement{
		digest: digest,
	}, nil
}

func (a *multiPortAgreement) verify(
	ports []int,
	tunnelPort int,
) error {
	if a == nil {
		return fmt.Errorf("port agreement rejected")
	}

	actual, err := multiPortAgreementDigest(
		ports, tunnelPort,
	)

	if err != nil {
		return fmt.Errorf("port agreement rejected")
	}

	if subtle.ConstantTimeCompare(
		a.digest[:], actual[:],
	) != 1 {
		return fmt.Errorf("port agreement rejected")
	}

	return nil
}
