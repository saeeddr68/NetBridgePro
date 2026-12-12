package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"testing"
	"time"
)

func securityTestPackage(
	t *testing.T,
	role string,
	now time.Time,
) secureRolePackage {
	t.Helper()

	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}

	caDER, err := x509.CreateCertificate(
		rand.Reader, ca, ca, caPub, caKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	usage := x509.ExtKeyUsageServerAuth
	configRole := "server"

	if role == "foreign" {
		usage = x509.ExtKeyUsageClientAuth
		configRole = "client"
	}

	node := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "Test Node"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{usage},
	}

	nodeDER, err := x509.CreateCertificate(
		rand.Reader, node, ca, pub, caKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	encode := func(kind string, data []byte) []byte {
		return pem.EncodeToMemory(&pem.Block{
			Type:  kind,
			Bytes: data,
		})
	}

	return secureRolePackage{
		Version: 1,
		Role:    role,
		Files: map[string][]byte{
			"config.json": sampleNativeConfig(configRole),
			"ca.crt":      encode("CERTIFICATE", caDER),
			"node.crt":    encode("CERTIFICATE", nodeDER),
			"node.key":    encode("PRIVATE KEY", keyDER),
		},
	}
}

func TestInstallerCertificateValidation(t *testing.T) {
	now := time.Now()

	for _, role := range []string{"iran", "foreign"} {
		t.Run(role, func(t *testing.T) {
			p := securityTestPackage(t, role, now)
			defer clearRoleFiles(p)

			if err := validateRoleCertificates(p, now); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInstallerCertificateRejections(t *testing.T) {
	now := time.Now()

	cases := []struct {
		name   string
		mutate func(*secureRolePackage)
		at     time.Time
	}{
		{
			"wrong-key",
			func(p *secureRolePackage) {
				other := securityTestPackage(t, "iran", now)
				p.Files["node.key"] = other.Files["node.key"]
			},
			now,
		},
		{
			"wrong-ca",
			func(p *secureRolePackage) {
				other := securityTestPackage(t, "iran", now)
				p.Files["ca.crt"] = other.Files["ca.crt"]
			},
			now,
		},
		{
			"wrong-role",
			func(p *secureRolePackage) {
				p.Role = "foreign"
				p.Files["config.json"] = sampleNativeConfig("client")
			},
			now,
		},
		{
			"expired-node",
			func(p *secureRolePackage) {},
			now.Add(2 * time.Hour),
		},
		{
			"expired-ca",
			func(p *secureRolePackage) {},
			now.Add(48 * time.Hour),
		},
		{
			"not-yet-valid",
			func(p *secureRolePackage) {},
			now.Add(-2 * time.Hour),
		},
		{
			"invalid-certificate",
			func(p *secureRolePackage) {
				p.Files["node.crt"] = []byte("invalid")
			},
			now,
		},
		{
			"trailing-certificate-data",
			func(p *secureRolePackage) {
				p.Files["node.crt"] = append(
					p.Files["node.crt"], []byte("unexpected")...,
				)
			},
			now,
		},
		{
			"ca-as-node",
			func(p *secureRolePackage) {
				p.Files["node.crt"] = p.Files["ca.crt"]
			},
			now,
		},
		{
			"invalid-config-role",
			func(p *secureRolePackage) {
				p.Files["config.json"] = sampleNativeConfig("client")
			},
			now,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := securityTestPackage(t, "iran", now)
			defer clearRoleFiles(p)

			tc.mutate(&p)

			if validateRoleCertificates(p, tc.at) == nil {
				t.Fatal("invalid certificate package accepted")
			}
		})
	}
}

func TestInstallerCoreDigest(t *testing.T) {
	data := []byte("trusted-core")
	expected := fmt.Sprintf("%x", sha256.Sum256(data))

	if err := validateCoreDigest(data, expected); err != nil {
		t.Fatal(err)
	}

	for _, hash := range []string{
		"",
		"invalid",
		fmt.Sprintf("%064x", 0),
	} {
		if validateCoreDigest(data, hash) == nil {
			t.Fatal("invalid digest accepted")
		}
	}

	if validateCoreDigest([]byte("modified"), expected) == nil {
		t.Fatal("modified core accepted")
	}

	if validateCoreDigest(nil, expected) == nil {
		t.Fatal("empty core accepted")
	}
}
