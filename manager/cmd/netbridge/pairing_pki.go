package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"time"
)

type pairingAuthority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

type pairingIdentity struct {
	cert []byte
	key  []byte
}

func pairingSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)

	for {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return nil, err
		}
		if n.Sign() > 0 {
			return n, nil
		}
	}
}

func pairingPEM(kind string, data []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{
		Type:  kind,
		Bytes: data,
	})
}

func pairingPrivatePEM(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	defer clear(der)

	return pairingPEM("PRIVATE KEY", der), nil
}

func newPairingAuthority(now time.Time) (*pairingAuthority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	serial, err := pairingSerial()
	if err != nil {
		return nil, err
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "NetBridge Private CA",
			Organization: []string{"NetBridge Pro"},
		},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(5 * 365 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageCRLSign,
	}

	der, err := x509.CreateCertificate(
		rand.Reader, template, template,
		&key.PublicKey, key,
	)
	if err != nil {
		return nil, err
	}

	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}

	return &pairingAuthority{
		cert: cert,
		key:  key,
		pem:  pairingPEM("CERTIFICATE", der),
	}, nil
}

func (a *pairingAuthority) issue(
	public *ecdsa.PublicKey,
	server bool,
	ip net.IP,
	now time.Time,
) ([]byte, error) {

	if a == nil || a.cert == nil || a.key == nil {
		return nil, fmt.Errorf("invalid pairing authority")
	}

	if public == nil || public.Curve != elliptic.P256() ||
		public.X == nil || public.Y == nil ||
		!public.Curve.IsOnCurve(public.X, public.Y) {
		return nil, fmt.Errorf("invalid node public key")
	}

	if now.Before(a.cert.NotBefore) ||
		!now.Before(a.cert.NotAfter) {
		return nil, fmt.Errorf("authority expired")
	}

	serial, err := pairingSerial()
	if err != nil {
		return nil, err
	}

	start := now.Add(-time.Minute)
	if start.Before(a.cert.NotBefore) {
		start = a.cert.NotBefore
	}

	end := now.Add(90 * 24 * time.Hour)
	if end.After(a.cert.NotAfter) {
		end = a.cert.NotAfter
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "foreign-01",
			Organization: []string{"NetBridge Pro"},
		},
		NotBefore:             start,
		NotAfter:              end,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},
	}

	if server {
		if ip == nil || ip.IsUnspecified() ||
			ip.IsMulticast() {
			return nil, fmt.Errorf("invalid server IP")
		}

		template.Subject.CommonName = "iran-server"
		template.IPAddresses = []net.IP{ip}
		template.ExtKeyUsage = []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		}
	}

	der, err := x509.CreateCertificate(
		rand.Reader, template, a.cert,
		public, a.key,
	)
	if err != nil {
		return nil, err
	}

	return pairingPEM("CERTIFICATE", der), nil
}

func (a *pairingAuthority) serverIdentity(
	ip net.IP,
	now time.Time,
) (pairingIdentity, error) {

	var id pairingIdentity

	key, err := ecdsa.GenerateKey(
		elliptic.P256(), rand.Reader,
	)
	if err != nil {
		return id, err
	}

	cert, err := a.issue(
		&key.PublicKey, true, ip, now,
	)
	if err != nil {
		return id, err
	}

	private, err := pairingPrivatePEM(key)
	if err != nil {
		return id, err
	}

	return pairingIdentity{
		cert: cert,
		key:  private,
	}, nil
}

func newPairingCSR() ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(
		elliptic.P256(), rand.Reader,
	)
	if err != nil {
		return nil, nil, err
	}

	csr, err := x509.CreateCertificateRequest(
		rand.Reader,
		&x509.CertificateRequest{
			Subject: pkix.Name{
				CommonName: "foreign-01",
			},
		},
		key,
	)
	if err != nil {
		return nil, nil, err
	}

	private, err := pairingPrivatePEM(key)
	if err != nil {
		return nil, nil, err
	}

	return csr, private, nil
}

func (a *pairingAuthority) signCSR(
	data []byte,
	now time.Time,
) ([]byte, error) {

	if len(data) == 0 || len(data) > 16384 {
		return nil, fmt.Errorf("invalid CSR size")
	}

	csr, err := x509.ParseCertificateRequest(data)
	if err != nil {
		return nil, fmt.Errorf("invalid CSR")
	}

	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("CSR signature rejected")
	}

	if csr.Subject.CommonName != "foreign-01" {
		return nil, fmt.Errorf("invalid node identity")
	}

	public, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("unsupported CSR key")
	}

	// Never copy untrusted CSR extensions or privileges.
	return a.issue(public, false, nil, now)
}

func pairingFingerprint(data []byte) (string, error) {
	cert, err := parseSingleCertificate(data)
	if err != nil {
		return "", err
	}

	digest := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(digest[:]), nil
}
