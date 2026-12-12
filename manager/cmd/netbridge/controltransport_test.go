package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"math/big"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func controlTransportTestKey(
	t *testing.T,
) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(
		elliptic.P256(), rand.Reader,
	)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func controlTransportTestPKI(
	t *testing.T,
) (tls.Certificate, tls.Certificate,
	*x509.CertPool, [32]byte, [32]byte) {
	t.Helper()

	now := time.Now()
	caKey := controlTransportTestKey(t)

	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Control Test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}

	der, err := x509.CreateCertificate(
		rand.Reader, ca, ca, &caKey.PublicKey, caKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	authority, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(authority)

	issue := func(
		serial int64,
		usage x509.ExtKeyUsage,
	) (tls.Certificate, [32]byte) {
		key := controlTransportTestKey(t)

		leaf := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: "localhost"},
			DNSNames:     []string{"localhost"},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{usage},
		}

		raw, err := x509.CreateCertificate(
			rand.Reader, leaf, authority,
			&key.PublicKey, caKey,
		)
		if err != nil {
			t.Fatal(err)
		}

		parsed, err := x509.ParseCertificate(raw)
		if err != nil {
			t.Fatal(err)
		}

		return tls.Certificate{
			Certificate: [][]byte{raw},
			PrivateKey:  key,
			Leaf:        parsed,
		}, controlTransportPin(parsed)
	}

	server, serverPin := issue(
		2, x509.ExtKeyUsageServerAuth,
	)

	client, clientPin := issue(
		3, x509.ExtKeyUsageClientAuth,
	)

	return server, client, roots, serverPin, clientPin
}

func TestControlTransportTLS(t *testing.T) {
	server, client, roots, serverPin, clientPin :=
		controlTransportTestPKI(t)

	for _, mode := range []string{
		"valid",
		"wrong_server_pin",
		"wrong_client_pin",
		"wrong_hostname",
		"missing_client_certificate",
		"wrong_ca",
		"wrong_alpn",
		"handler_failure",
	} {
		t.Run(mode, func(t *testing.T) {
			sp, cp := serverPin, clientPin
			hostname := "localhost"

			if mode == "wrong_server_pin" {
				sp[0] ^= 1
			}
			if mode == "wrong_client_pin" {
				cp[0] ^= 1
			}
			if mode == "wrong_hostname" {
				hostname = "invalid.example"
			}

			sc, err := controlTransportTLS(
				server, roots, cp, true, "",
			)
			if err != nil {
				t.Fatal(err)
			}

			cc, err := controlTransportTLS(
				client, roots, sp, false, hostname,
			)
			if err != nil {
				t.Fatal(err)
			}

			switch mode {
			case "missing_client_certificate":
				cc.Certificates = nil
			case "wrong_ca":
				cc.RootCAs = x509.NewCertPool()
			case "wrong_alpn":
				cc.NextProtos = []string{"invalid"}
			}

			listener, err := net.Listen(
				"tcp", "127.0.0.1:0",
			)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			defer cancel()

			var calls atomic.Int32
			done := make(chan error, 1)

			go func() {
				raw, err := listener.Accept()
				if err != nil {
					done <- err
					return
				}

				done <- controlTransportServe(
					ctx, raw, sc,
					func(
						_ context.Context,
						req controlTransportRequest,
					) error {
						calls.Add(1)
						if mode == "handler_failure" {
							return errors.New("injected failure")
						}
						return nil
					},
				)
			}()

			id, err := controlNewID()
			if err != nil {
				t.Fatal(err)
			}

			err = controlTransportCall(
				ctx, listener.Addr().String(), cc,
				controlTransportRequest{
					Version: 1,
					ID:      id,
					Action:  "status",
				},
			)

			listener.Close()

			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("server did not terminate")
			}

			if mode == "valid" {
				if err != nil || calls.Load() != 1 {
					t.Fatalf("valid exchange failed: %v", err)
				}
			} else if mode == "handler_failure" {
				if err == nil || calls.Load() != 1 {
					t.Fatal("handler failure concealed")
				}
			} else {
				if err == nil || calls.Load() != 0 {
					t.Fatal("unauthorized peer reached handler")
				}
			}
		})
	}
}

func TestControlTransportFrames(t *testing.T) {
	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	req := controlTransportRequest{
		Version: 1, ID: id, Action: "status",
	}

	var buf bytes.Buffer

	if err := controlTransportWrite(&buf, req); err != nil {
		t.Fatal(err)
	}

	var decoded controlTransportRequest

	if err := controlTransportRead(
		&buf, &decoded,
	); err != nil {
		t.Fatal(err)
	}

	if decoded.ID != id ||
		decoded.Action != "status" {
		t.Fatal("frame mismatch")
	}

	for _, size := range []uint32{
		0, controlTransportLimit + 1, 0xffffffff,
	} {
		var header [4]byte
		binary.BigEndian.PutUint32(header[:], size)

		if controlTransportRead(
			bytes.NewReader(header[:]), &decoded,
		) == nil {
			t.Fatal("invalid frame accepted")
		}
	}

	if controlTransportRead(
		bytes.NewReader([]byte{0, 0, 0, 8, 1}),
		&decoded,
	) == nil {
		t.Fatal("truncated frame accepted")
	}
}

func TestControlTransportValidation(t *testing.T) {
	id, err := controlNewID()
	if err != nil {
		t.Fatal(err)
	}

	a, _ := managedEditorPair()

	for _, action := range []string{
		"prepare", "apply", "verify",
		"rollback", "commit", "status",
	} {
		req := controlTransportRequest{
			Version: 1, ID: id, Action: action,
		}

		if action == "prepare" {
			req.Config = a
		}

		if err := controlTransportValidate(req); err != nil {
			t.Fatal(action, err)
		}
	}

	invalid := []controlTransportRequest{
		{Version: 2, ID: id, Action: "status"},
		{Version: 1, ID: "../escape", Action: "status"},
		{Version: 1, ID: id, Action: "shell"},
		{Version: 1, ID: id, Action: "prepare"},
		{Version: 1, ID: id, Action: "prepare",
			Config: []byte("invalid")},
		{Version: 1, ID: id, Action: "apply",
			Config: a},
		{Version: 1, ID: id, Action: "prepare",
			Config: make([]byte, controlTransportLimit)},
	}

	for i, req := range invalid {
		if controlTransportValidate(req) == nil {
			t.Fatal("invalid request accepted", i)
		}
	}
}
