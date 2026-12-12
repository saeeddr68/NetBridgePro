package security

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"
)

func TestMuxTLSProtocolIdentity(t *testing.T) {
	if ALPN != "netbridge/1" {
		t.Fatal("legacy ALPN changed")
	}

	if MuxALPN != "netbridge-mux/1" {
		t.Fatal("invalid MUX ALPN")
	}

	if ALPN == MuxALPN {
		t.Fatal("protocol identities overlap")
	}
}

func TestMuxTLSRejectInvalidConfig(t *testing.T) {
	cases := []struct {
		name   string
		config *tls.Config
	}{
		{"nil", nil},
		{"missing-alpn", &tls.Config{
			SessionTicketsDisabled: true,
		}},
		{"legacy-alpn", &tls.Config{
			NextProtos:             []string{ALPN},
			SessionTicketsDisabled: true,
		}},
		{"mixed-alpn", &tls.Config{
			NextProtos:             []string{ALPN, MuxALPN},
			SessionTicketsDisabled: true,
		}},
		{"tickets-enabled", &tls.Config{
			NextProtos: []string{MuxALPN},
		}},
		{"session-cache", &tls.Config{
			NextProtos:             []string{MuxALPN},
			SessionTicketsDisabled: true,
			ClientSessionCache:     tls.NewLRUClientSessionCache(1),
		}},
		{"dynamic-config", &tls.Config{
			NextProtos:             []string{MuxALPN},
			SessionTicketsDisabled: true,
			GetConfigForClient: func(
				*tls.ClientHelloInfo,
			) (*tls.Config, error) {
				return nil, nil
			},
		}},
		{"insecure-verification", &tls.Config{
			NextProtos:             []string{MuxALPN},
			SessionTicketsDisabled: true,
			InsecureSkipVerify:     true,
			MinVersion:             tls.VersionTLS13,
			MaxVersion:             tls.VersionTLS13,
		}},
		{"tls12", &tls.Config{
			NextProtos:             []string{MuxALPN},
			SessionTicketsDisabled: true,
			MinVersion:             tls.VersionTLS12,
			MaxVersion:             tls.VersionTLS12,
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			left, right := net.Pipe()
			defer left.Close()
			defer right.Close()

			secure, err := MuxSecureHandshake(
				context.Background(),
				left,
				tc.config,
				true,
				time.Second,
			)

			if secure != nil || err == nil {
				if secure != nil {
					secure.Close()
				}

				t.Fatal("invalid TLS config accepted")
			}

			err = right.SetReadDeadline(
				time.Now().Add(time.Second),
			)

			if err != nil && err != io.ErrClosedPipe {
				t.Fatal(err)
			}

			var data [1]byte

			n, err := right.Read(data[:])

			if n != 0 || err != io.EOF {
				t.Fatalf(
					"expected closed connection: n=%d err=%v",
					n, err,
				)
			}
		})
	}
}
