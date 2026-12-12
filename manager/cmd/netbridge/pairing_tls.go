package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

const pairingNetworkTimeout = 15 * time.Second
const pairingMessageLimit = 64 * 1024

type pairingEnrollmentRequest struct {
	Agreement string `json:"port_agreement,omitempty"`
	Token     string `json:"token"`
	CSR       []byte `json:"csr"`
}

type pairingEnrollmentResponse struct {
	Agreement         string `json:"port_agreement,omitempty"`
	CA                []byte `json:"ca"`
	Certificate       []byte `json:"certificate"`
	ServerCertificate []byte `json:"server_certificate"`
}

func pairingReadMessage(r io.Reader, dst any) error {
	decoder := json.NewDecoder(
		io.LimitReader(r, pairingMessageLimit),
	)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("invalid pairing message")
	}

	return nil
}

func pairingServerTLS(
	id pairingIdentity,
) (*tls.Config, error) {

	cert, err := tls.X509KeyPair(id.cert, id.key)
	if err != nil {
		return nil, err
	}

	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{cert},
		SessionTicketsDisabled: true,
	}, nil
}

func pairingClientTLS(
	p pairingKey,
) (*tls.Config, error) {

	if err := p.validate(time.Now()); err != nil {
		return nil, err
	}

	expected, err := hex.DecodeString(p.Fingerprint)
	if err != nil || len(expected) != 32 {
		return nil, fmt.Errorf("invalid server fingerprint")
	}

	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: p.IP,

		// Standard trust is replaced by mandatory
		// certificate pinning for this enrollment only.
		InsecureSkipVerify: true,

		VerifyConnection: func(
			state tls.ConnectionState,
		) error {

			if len(state.PeerCertificates) != 1 {
				return fmt.Errorf("unexpected certificate chain")
			}

			cert := state.PeerCertificates[0]
			actual := sha256.Sum256(cert.Raw)

			if subtle.ConstantTimeCompare(
				actual[:], expected,
			) != 1 {
				return fmt.Errorf("server fingerprint mismatch")
			}

			now := time.Now()

			if now.Before(cert.NotBefore) ||
				!now.Before(cert.NotAfter) {
				return fmt.Errorf("server certificate expired")
			}

			if cert.IsCA ||
				cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
				len(cert.ExtKeyUsage) != 1 ||
				cert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
				return fmt.Errorf("invalid server certificate role")
			}

			return cert.VerifyHostname(p.IP)
		},
	}, nil
}

func pairingHandleEnrollment(
	raw net.Conn,
	config *tls.Config,
	auth *pairingAuthorization,
	ca *pairingAuthority,
	server pairingIdentity,
) ([]byte, error) {

	defer raw.Close()

	deadline := time.Now().Add(pairingNetworkTimeout)

	if auth == nil || ca == nil {
		return nil, fmt.Errorf("invalid enrollment state")
	}

	if auth.expires.Before(deadline) {
		deadline = auth.expires
	}

	if err := raw.SetDeadline(deadline); err != nil {
		return nil, err
	}

	conn := tls.Server(raw, config)
	defer conn.Close()

	if err := conn.Handshake(); err != nil {
		return nil, fmt.Errorf("pairing TLS handshake failed")
	}

	var request pairingEnrollmentRequest

	if err := pairingReadMessage(
		conn, &request,
	); err != nil {
		return nil, err
	}

	defer clear(request.CSR)

	if err := auth.consumeAgreement(request.Token, request.Agreement, time.Now()); err != nil {
		return nil, err
	}

	clientCert, err := ca.signCSR(
		request.CSR, time.Now(),
	)
	if err != nil {
		return nil, err
	}

	response := pairingEnrollmentResponse{
		Agreement:         request.Agreement,
		CA:                ca.pem,
		Certificate:       clientCert,
		ServerCertificate: server.cert,
	}

	if err := json.NewEncoder(conn).Encode(
		response,
	); err != nil {
		return nil, fmt.Errorf("enrollment response failed")
	}

	return clientCert, nil
}

func pairingValidateEnrollment(
	p pairingKey,
	response pairingEnrollmentResponse,
	private []byte,
) error {

	ca, err := parseSingleCertificate(response.CA)
	if err != nil {
		return err
	}

	if !ca.IsCA ||
		!ca.BasicConstraintsValid ||
		ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		return fmt.Errorf("invalid enrollment CA")
	}

	if err := ca.CheckSignatureFrom(ca); err != nil {
		return fmt.Errorf("invalid CA signature")
	}

	fingerprint, err := pairingFingerprint(
		response.ServerCertificate,
	)
	if err != nil || fingerprint != p.Fingerprint {
		return fmt.Errorf("enrollment fingerprint mismatch")
	}

	server, err := parseSingleCertificate(
		response.ServerCertificate,
	)
	if err != nil {
		return err
	}

	client, err := parseSingleCertificate(
		response.Certificate,
	)
	if err != nil {
		return err
	}

	if client.IsCA ||
		client.Subject.CommonName != "foreign-01" ||
		len(client.ExtKeyUsage) != 1 ||
		client.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		return fmt.Errorf("invalid client identity")
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca)

	if _, err := server.Verify(x509.VerifyOptions{
		Roots:   roots,
		DNSName: p.IP,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
	}); err != nil {
		return err
	}

	if _, err := client.Verify(x509.VerifyOptions{
		Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},
	}); err != nil {
		return err
	}

	if _, err := tls.X509KeyPair(
		response.Certificate, private,
	); err != nil {
		return fmt.Errorf("enrolled private key mismatch")
	}

	return nil
}

func pairingExchange(
	raw net.Conn,
	p pairingKey,
) (
	pairingEnrollmentResponse,
	[]byte,
	error,
) {
	return pairingExchangeAgreement(raw, p, nil)
}

func pairingExchangeAgreement(
	raw net.Conn,
	p pairingKey,
	agreement *multiPortAgreement,
) (
	pairingEnrollmentResponse,
	[]byte,
	error,
) {

	var response pairingEnrollmentResponse

	defer raw.Close()

	config, err := pairingClientTLS(p)
	if err != nil {
		return response, nil, err
	}

	deadline := time.Now().Add(pairingNetworkTimeout)
	expires := time.Unix(p.Expires, 0)

	if expires.Before(deadline) {
		deadline = expires
	}

	if err := raw.SetDeadline(deadline); err != nil {
		return response, nil, err
	}

	conn := tls.Client(raw, config)
	defer conn.Close()

	if err := conn.Handshake(); err != nil {
		return response, nil, err
	}

	csr, private, err := newPairingCSR()
	if err != nil {
		return response, nil, err
	}

	defer clear(csr)

	success := false

	defer func() {
		if !success {
			clear(private)
		}
	}()

	request := pairingEnrollmentRequest{
		Agreement: enrollmentAgreementText(agreement),
		Token:     p.Token,
		CSR:       csr,
	}

	if err := json.NewEncoder(conn).Encode(
		request,
	); err != nil {
		return response, nil, err
	}

	if err := raw.SetDeadline(time.Now().Add(2 * time.Minute)); err != nil {
		return response, nil, err
	}
	if err := pairingReadMessage(
		conn, &response,
	); err != nil {
		return response, nil, err
	}

	if err := verifyEnrollmentAgreement(
		agreement, response.Agreement,
	); err != nil {
		return response, nil, err
	}

	if err := pairingValidateEnrollment(
		p, response, private,
	); err != nil {
		return response, nil, err
	}

	success = true

	return response, private, nil
}

func pairingDial(
	p pairingKey,
) (
	pairingEnrollmentResponse,
	[]byte,
	error,
) {

	var response pairingEnrollmentResponse

	if err := p.validate(time.Now()); err != nil {
		return response, nil, err
	}

	address := net.JoinHostPort(
		p.IP, strconv.Itoa(p.TunnelPort),
	)

	timeout := time.Until(time.Unix(p.Expires, 0))

	if timeout > pairingNetworkTimeout {
		timeout = pairingNetworkTimeout
	}

	if timeout <= 0 {
		return response, nil, fmt.Errorf("pairing expired")
	}

	raw, err := net.DialTimeout(
		"tcp", address, timeout,
	)
	if err != nil {
		return response, nil, err
	}

	return pairingExchange(raw, p)
}
