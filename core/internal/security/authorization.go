package security

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const MaxAllowedPeers = 256

var ErrUnauthorizedPeer = errors.New("unauthorized peer")

type PeerAllowlist struct {
	allowed map[[sha256.Size]byte]struct{}
}

func CertificateFingerprint(cert *x509.Certificate) (string, error) {
	if cert == nil || len(cert.Raw) == 0 {
		return "", fmt.Errorf("invalid certificate")
	}

	sum := sha256.Sum256(cert.Raw)

	return hex.EncodeToString(sum[:]), nil
}

func FingerprintPEM(data []byte) (string, error) {
	cert, err := ParseCertificate(data)
	if err != nil {
		return "", err
	}

	return CertificateFingerprint(cert)
}

func NewPeerAllowlist(fingerprints []string) (*PeerAllowlist, error) {
	if len(fingerprints) == 0 {
		return nil, fmt.Errorf("peer allowlist cannot be empty")
	}

	if len(fingerprints) > MaxAllowedPeers {
		return nil, fmt.Errorf("peer allowlist exceeds limit")
	}

	allowed := make(map[[sha256.Size]byte]struct{})

	for _, value := range fingerprints {
		value = strings.TrimSpace(value)

		if len(value) != sha256.Size*2 {
			return nil, fmt.Errorf("invalid fingerprint length")
		}

		decoded, err := hex.DecodeString(value)
		if err != nil {
			return nil, fmt.Errorf("invalid fingerprint encoding")
		}

		var sum [sha256.Size]byte
		copy(sum[:], decoded)

		if _, exists := allowed[sum]; exists {
			return nil, fmt.Errorf("duplicate fingerprint")
		}

		allowed[sum] = struct{}{}
	}

	return &PeerAllowlist{
		allowed: allowed,
	}, nil
}

func (a *PeerAllowlist) Count() int {
	if a == nil {
		return 0
	}

	return len(a.allowed)
}

func (a *PeerAllowlist) Authorize(cert *x509.Certificate) error {
	if a == nil ||
		len(a.allowed) == 0 ||
		cert == nil ||
		len(cert.Raw) == 0 {
		return ErrUnauthorizedPeer
	}

	sum := sha256.Sum256(cert.Raw)

	if _, exists := a.allowed[sum]; !exists {
		return ErrUnauthorizedPeer
	}

	return nil
}

func (a *PeerAllowlist) VerifyConnection(
	state tls.ConnectionState,
) error {
	return a.verifyConnectionProtocol(state, ALPN)
}

func (a *PeerAllowlist) verifyConnectionProtocol(
	state tls.ConnectionState,
	expectedALPN string,
) error {
	if state.Version != tls.VersionTLS13 ||
		state.NegotiatedProtocol != expectedALPN ||
		state.DidResume ||
		len(state.VerifiedChains) == 0 ||
		len(state.PeerCertificates) == 0 {
		return ErrUnauthorizedPeer
	}

	return a.Authorize(state.PeerCertificates[0])
}

func WithPeerAuthorization(
	cfg *tls.Config,
	allowlist *PeerAllowlist,
) (*tls.Config, error) {
	if cfg == nil {
		return nil, fmt.Errorf("TLS configuration required")
	}

	if allowlist == nil || allowlist.Count() == 0 {
		return nil, fmt.Errorf("peer allowlist required")
	}

	if cfg.InsecureSkipVerify ||
		cfg.MinVersion != tls.VersionTLS13 ||
		cfg.MaxVersion != tls.VersionTLS13 ||
		!cfg.SessionTicketsDisabled {
		return nil, fmt.Errorf("insecure TLS configuration")
	}

	if cfg.GetConfigForClient != nil {
		return nil, fmt.Errorf("dynamic TLS configuration unsupported")
	}

	if len(cfg.NextProtos) != 1 {
		return nil, fmt.Errorf("exactly one ALPN required")
	}

	expectedALPN := cfg.NextProtos[0]

	if expectedALPN != ALPN && expectedALPN != MuxALPN {
		return nil, fmt.Errorf("unsupported ALPN")
	}

	clone := cfg.Clone()
	clone.NextProtos = []string{expectedALPN}
	previous := clone.VerifyConnection

	clone.VerifyConnection = func(state tls.ConnectionState) error {
		if err := allowlist.verifyConnectionProtocol(state, expectedALPN); err != nil {
			return err
		}

		if previous != nil {
			return previous(state)
		}

		return nil
	}

	return clone, nil
}
