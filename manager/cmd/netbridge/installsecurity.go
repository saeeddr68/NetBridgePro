package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"
	"time"
)

func parseSingleCertificate(data []byte) (*x509.Certificate, error) {
	data = bytes.TrimSpace(data)

	if !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) {
		return nil, fmt.Errorf("certificate PEM required")
	}

	block, rest := pem.Decode(data)

	if block == nil ||
		block.Type != "CERTIFICATE" ||
		len(bytes.TrimSpace(rest)) != 0 ||
		len(block.Headers) != 0 {
		return nil, fmt.Errorf("invalid certificate PEM")
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("invalid X509 certificate")
	}

	return cert, nil
}

func validateRoleCertificates(
	p secureRolePackage,
	now time.Time,
) error {
	if err := p.validate(); err != nil {
		return err
	}

	if _, err := prepareNativeConfig(
		p.Files["config.json"], p.Role,
	); err != nil {
		return err
	}

	ca, err := parseSingleCertificate(p.Files["ca.crt"])
	if err != nil {
		return fmt.Errorf("invalid CA: %w", err)
	}

	if !ca.IsCA ||
		!ca.BasicConstraintsValid ||
		ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		return fmt.Errorf("invalid CA constraints")
	}

	if err := ca.CheckSignatureFrom(ca); err != nil {
		return fmt.Errorf("CA self-signature rejected")
	}

	if now.Before(ca.NotBefore) || now.After(ca.NotAfter) {
		return fmt.Errorf("CA outside validity period")
	}

	node, err := parseSingleCertificate(p.Files["node.crt"])
	if err != nil {
		return fmt.Errorf("invalid node certificate: %w", err)
	}

	if node.IsCA {
		return fmt.Errorf("node must not be a CA")
	}

	if node.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		return fmt.Errorf("node signing usage required")
	}

	keyData := bytes.TrimSpace(p.Files["node.key"])

	if !bytes.HasPrefix(keyData, []byte("-----BEGIN ")) {
		return fmt.Errorf("private key PEM required")
	}

	keyBlock, rest := pem.Decode(keyData)

	if keyBlock == nil ||
		len(bytes.TrimSpace(rest)) != 0 ||
		len(keyBlock.Headers) != 0 {
		return fmt.Errorf("invalid private key PEM")
	}

	switch keyBlock.Type {
	case "PRIVATE KEY", "EC PRIVATE KEY", "RSA PRIVATE KEY":
	default:
		return fmt.Errorf("unsupported private key type")
	}

	if _, err := tls.X509KeyPair(
		p.Files["node.crt"],
		p.Files["node.key"],
	); err != nil {
		return fmt.Errorf("certificate and key mismatch")
	}

	usage := x509.ExtKeyUsageServerAuth

	if p.Role == "foreign" {
		usage = x509.ExtKeyUsageClientAuth
	}

	if len(node.ExtKeyUsage) != 1 ||
		node.ExtKeyUsage[0] != usage ||
		len(node.UnknownExtKeyUsage) != 0 {
		return fmt.Errorf("certificate role mismatch")
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca)

	if _, err := node.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{usage},
	}); err != nil {
		return fmt.Errorf("certificate chain rejected: %w", err)
	}

	return nil
}

func validateCoreDigest(data []byte, expected string) error {
	expected = strings.TrimSpace(expected)

	decoded, err := hex.DecodeString(expected)

	if err != nil || len(decoded) != sha256.Size {
		return fmt.Errorf("trusted SHA256 required")
	}

	if len(data) == 0 || len(data) > 64*1024*1024 {
		return fmt.Errorf("invalid core size")
	}

	digest := sha256.Sum256(data)

	if !bytes.Equal(digest[:], decoded) {
		return fmt.Errorf("core SHA256 mismatch")
	}

	return nil
}
