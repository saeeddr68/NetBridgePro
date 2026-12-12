package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const pairingPrefix = "NBP1-"
const pairingTTL = 10 * time.Minute

type pairingKey struct {
	Version     int    `json:"v"`
	IP          string `json:"ip"`
	TunnelPort  int    `json:"tp"`
	ConfigPort  int    `json:"cp"`
	Token       string `json:"token"`
	Fingerprint string `json:"fp"`
	Expires     int64  `json:"exp"`
}

func (p pairingKey) validate(now time.Time) error {
	if p.Version != 1 {
		return fmt.Errorf("unsupported pairing version")
	}

	ip := net.ParseIP(p.IP)
	if ip == nil || ip.IsUnspecified() ||
		ip.IsMulticast() || ip.IsLoopback() {
		return fmt.Errorf("invalid pairing address")
	}

	if p.TunnelPort < 1 || p.TunnelPort > 65535 ||
		p.ConfigPort < 1 || p.ConfigPort > 65535 ||
		p.TunnelPort == p.ConfigPort {
		return fmt.Errorf("invalid pairing ports")
	}

	token, err := base64.RawURLEncoding.DecodeString(p.Token)
	if err != nil || len(token) != 32 {
		return fmt.Errorf("invalid pairing token")
	}
	defer clear(token)

	fp, err := hex.DecodeString(p.Fingerprint)
	if err != nil || len(fp) != 32 {
		return fmt.Errorf("invalid certificate fingerprint")
	}

	if p.Expires <= now.Unix() {
		return fmt.Errorf("pairing key expired")
	}

	if p.Expires > now.Add(pairingTTL).Unix() {
		return fmt.Errorf("invalid pairing expiration")
	}

	return nil
}

func newPairingKey(
	ip string,
	tunnelPort, configPort int,
	fingerprint string,
	now time.Time,
) (pairingKey, error) {
	var p pairingKey
	secret := make([]byte, 32)
	defer clear(secret)

	if _, err := rand.Read(secret); err != nil {
		return p, err
	}

	p = pairingKey{
		Version:     1,
		IP:          ip,
		TunnelPort:  tunnelPort,
		ConfigPort:  configPort,
		Token:       base64.RawURLEncoding.EncodeToString(secret),
		Fingerprint: strings.ToLower(fingerprint),
		Expires:     now.Add(pairingTTL).Unix(),
	}

	if err := p.validate(now); err != nil {
		return pairingKey{}, err
	}

	return p, nil
}

func encodePairingKey(p pairingKey, now time.Time) (string, error) {
	if err := p.validate(now); err != nil {
		return "", err
	}

	data, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	defer clear(data)

	return pairingPrefix +
		base64.RawURLEncoding.EncodeToString(data), nil
}

func decodePairingKey(value string, now time.Time) (pairingKey, error) {
	var p pairingKey

	value = strings.TrimSpace(value)

	if len(value) > 4096 ||
		!strings.HasPrefix(value, pairingPrefix) {
		return p, fmt.Errorf("invalid pairing key")
	}

	data, err := base64.RawURLEncoding.DecodeString(
		strings.TrimPrefix(value, pairingPrefix),
	)
	if err != nil {
		return p, fmt.Errorf("invalid pairing encoding")
	}
	defer clear(data)

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&p); err != nil {
		return pairingKey{}, fmt.Errorf("invalid pairing data")
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return pairingKey{}, fmt.Errorf("unexpected pairing data")
	}

	if err := p.validate(now); err != nil {
		return pairingKey{}, err
	}

	return p, nil
}
