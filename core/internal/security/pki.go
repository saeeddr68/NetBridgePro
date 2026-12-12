package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"
)

const (
	CAValidity   = 5 * 365 * 24 * time.Hour
	NodeValidity = 90 * 24 * time.Hour
)

type Role string

const (
	RoleServer Role = "server"
	RoleClient Role = "client"
)

type Identity struct {
	CertificatePEM []byte
	PrivateKeyPEM  []byte
}

type Authority struct {
	Certificate    *x509.Certificate
	privateKey     *ecdsa.PrivateKey
	CertificatePEM []byte
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)

	for {
		serial, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return nil, err
		}

		if serial.Sign() > 0 {
			return serial, nil
		}
	}
}

func NewAuthority(name string) (*Authority, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("CA name is required")
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   name,
			Organization: []string{"NetBridge Pro"},
		},
		NotBefore:          now.Add(-time.Minute),
		NotAfter:           now.Add(CAValidity),
		SignatureAlgorithm: x509.ECDSAWithSHA256,
		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		template,
		&key.PublicKey,
		key,
	)
	if err != nil {
		return nil, err
	}

	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}

	return &Authority{
		Certificate: cert,
		privateKey:  key,
		CertificatePEM: pem.EncodeToMemory(
			&pem.Block{
				Type:  "CERTIFICATE",
				Bytes: der,
			},
		),
	}, nil
}

func (a *Authority) Issue(
	name string,
	role Role,
	dnsNames []string,
	ipAddresses []net.IP,
) (*Identity, error) {

	if a == nil ||
		a.Certificate == nil ||
		a.privateKey == nil {
		return nil, fmt.Errorf("invalid authority")
	}

	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("node name is required")
	}

	var usage x509.ExtKeyUsage

	switch role {
	case RoleServer:
		usage = x509.ExtKeyUsageServerAuth

		if len(dnsNames) == 0 &&
			len(ipAddresses) == 0 {
			return nil, fmt.Errorf(
				"server requires DNS or IP SAN",
			)
		}

	case RoleClient:
		usage = x509.ExtKeyUsageClientAuth

	default:
		return nil, fmt.Errorf("invalid node role")
	}

	for _, dns := range dnsNames {
		if strings.TrimSpace(dns) == "" ||
			strings.ContainsAny(dns, " \t\r\n/*\\") {
			return nil, fmt.Errorf("invalid DNS SAN")
		}
	}

	for _, ip := range ipAddresses {
		if ip.To16() == nil {
			return nil, fmt.Errorf("invalid IP SAN")
		}
	}

	now := time.Now().UTC()

	if now.Before(a.Certificate.NotBefore) ||
		!now.Before(a.Certificate.NotAfter) {
		return nil, fmt.Errorf("CA is not currently valid")
	}

	expires := now.Add(NodeValidity)

	if expires.After(a.Certificate.NotAfter) {
		expires = a.Certificate.NotAfter
	}

	key, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)
	if err != nil {
		return nil, err
	}

	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}

	notBefore := now.Add(-time.Minute)
	if notBefore.Before(a.Certificate.NotBefore) {
		notBefore = a.Certificate.NotBefore
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   name,
			Organization: []string{"NetBridge Pro"},
		},
		NotBefore:             notBefore,
		NotAfter:              expires,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{usage},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddresses,
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		a.Certificate,
		&key.PublicKey,
		a.privateKey,
	)
	if err != nil {
		return nil, err
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}

	return &Identity{
		CertificatePEM: pem.EncodeToMemory(
			&pem.Block{
				Type:  "CERTIFICATE",
				Bytes: der,
			},
		),
		PrivateKeyPEM: pem.EncodeToMemory(
			&pem.Block{
				Type:  "PRIVATE KEY",
				Bytes: keyDER,
			},
		),
	}, nil
}

func ParseCertificate(data []byte) (*x509.Certificate, error) {
	block, rest := pem.Decode(data)

	if block == nil ||
		block.Type != "CERTIFICATE" ||
		strings.TrimSpace(string(rest)) != "" {
		return nil, fmt.Errorf("invalid certificate PEM")
	}

	return x509.ParseCertificate(block.Bytes)
}
