package main

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

const multiPortPairingPrefix = "NBP3-"
const multiPortPairingMaxLength = 1024

type multiPortPairingKey struct {
	Base  pairingKey
	Ports []int
}

func (p multiPortPairingKey) validate(now time.Time) error {
	if err := p.Base.validate(now); err != nil {
		return err
	}

	if err := validateMultiPorts(
		p.Ports, p.Base.TunnelPort,
	); err != nil {
		return err
	}

	if p.Ports[0] != p.Base.ConfigPort {
		return fmt.Errorf("primary pairing port mismatch")
	}

	return nil
}

// Preserve the existing compact key, including its
// complete token and certificate fingerprint.
func encodeMultiPortPairing(
	p multiPortPairingKey,
	now time.Time,
) (string, error) {
	if err := p.validate(now); err != nil {
		return "", err
	}

	base, err := compactPairingEncode(p.Base, now)
	if err != nil {
		return "", err
	}

	// Keep the original format for single-port installs.
	if len(p.Ports) == 1 {
		return base, nil
	}

	if !strings.HasPrefix(base, "NBP2-") {
		return "", fmt.Errorf("unexpected base key format")
	}

	raw, err := base64.RawURLEncoding.Strict().DecodeString(
		strings.TrimPrefix(base, "NBP2-"),
	)
	if err != nil {
		return "", fmt.Errorf("invalid base key encoding")
	}
	defer clear(raw)

	if len(raw) != 76 && len(raw) != 88 {
		return "", fmt.Errorf("invalid base key length")
	}

	// Layout:
	// base length: uint8
	// original compact key payload
	// port count: uint16
	// ordered port list: uint16 per port

	data := make([]byte, 1+len(raw)+2+2*len(p.Ports))
	defer clear(data)

	data[0] = byte(len(raw))
	copy(data[1:], raw)

	offset := 1 + len(raw)

	binary.BigEndian.PutUint16(
		data[offset:], uint16(len(p.Ports)),
	)
	offset += 2

	for _, port := range p.Ports {
		binary.BigEndian.PutUint16(
			data[offset:], uint16(port),
		)
		offset += 2
	}

	result := multiPortPairingPrefix +
		base64.RawURLEncoding.EncodeToString(data)

	if len(result) > multiPortPairingMaxLength {
		return "", fmt.Errorf("pairing key too long")
	}

	return result, nil
}

func decodeMultiPortPairing(
	value string,
	now time.Time,
) (multiPortPairingKey, error) {
	var zero multiPortPairingKey

	value = strings.TrimSpace(value)

	if !strings.HasPrefix(value, multiPortPairingPrefix) {
		base, err := compactPairingDecode(value, now)
		if err != nil {
			return zero, err
		}

		result := multiPortPairingKey{
			Base:  base,
			Ports: []int{base.ConfigPort},
		}

		if err := result.validate(now); err != nil {
			return zero, err
		}

		return result, nil
	}

	if len(value) > multiPortPairingMaxLength {
		return zero, fmt.Errorf("pairing key too long")
	}

	encoded := strings.TrimPrefix(
		value, multiPortPairingPrefix,
	)

	if strings.ContainsAny(encoded, "\r\n\t ") {
		return zero, fmt.Errorf("invalid pairing encoding")
	}

	data, err := base64.RawURLEncoding.Strict().DecodeString(
		encoded,
	)
	if err != nil {
		return zero, fmt.Errorf("invalid pairing encoding")
	}
	defer clear(data)

	if len(data) < 1 {
		return zero, fmt.Errorf("empty pairing payload")
	}

	size := int(data[0])

	if size != 76 && size != 88 {
		return zero, fmt.Errorf("invalid base key size")
	}

	if len(data) < 1+size+2 {
		return zero, fmt.Errorf("truncated pairing payload")
	}

	offset := 1 + size

	count := int(binary.BigEndian.Uint16(data[offset:]))
	offset += 2

	if count < 2 || count > multiPortLimit {
		return zero, fmt.Errorf("invalid pairing port count")
	}

	if len(data) != offset+2*count {
		return zero, fmt.Errorf("invalid pairing payload size")
	}

	baseText := "NBP2-" +
		base64.RawURLEncoding.EncodeToString(
			data[1:1+size],
		)

	base, err := compactPairingDecode(baseText, now)
	if err != nil {
		return zero, err
	}

	ports := make([]int, count)

	for i := range ports {
		ports[i] = int(binary.BigEndian.Uint16(
			data[offset : offset+2],
		))
		offset += 2
	}

	result := multiPortPairingKey{
		Base:  base,
		Ports: ports,
	}

	if err := result.validate(now); err != nil {
		return zero, err
	}

	return result, nil
}
