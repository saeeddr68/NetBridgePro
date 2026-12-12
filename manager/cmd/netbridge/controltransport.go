package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"
)

const controlTransportLimit = 1024 * 1024
const controlTransportALPN = "netbridge-control/1"
const controlTransportTimeout = 30 * time.Second

type controlTransportRequest struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	Action  string `json:"action"`
	Config  []byte `json:"config,omitempty"`
}

type controlTransportResponse struct {
	Data    []byte `json:"data,omitempty"`
	Version int    `json:"version"`
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

type controlTransportHandler func(
	context.Context,
	controlTransportRequest,
) error

func controlTransportPin(
	cert *x509.Certificate,
) [32]byte {
	return sha256.Sum256(cert.Raw)
}

func controlTransportTLS(
	cert tls.Certificate,
	roots *x509.CertPool,
	peerPin [32]byte,
	server bool,
	serverName string,
) (*tls.Config, error) {
	if roots == nil ||
		len(cert.Certificate) == 0 ||
		peerPin == ([32]byte{}) {
		return nil, errors.New("missing TLS identity")
	}

	if !server && serverName == "" {
		return nil, errors.New("server name required")
	}

	cfg := &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{cert},
		NextProtos:             []string{controlTransportALPN},
		SessionTicketsDisabled: true,
		VerifyConnection: func(
			state tls.ConnectionState,
		) error {
			if state.Version != tls.VersionTLS13 ||
				state.NegotiatedProtocol != controlTransportALPN ||
				len(state.VerifiedChains) == 0 ||
				len(state.PeerCertificates) == 0 {
				return errors.New("unverified control peer")
			}

			actual := controlTransportPin(
				state.PeerCertificates[0],
			)

			if subtle.ConstantTimeCompare(
				actual[:], peerPin[:],
			) != 1 {
				return errors.New("peer certificate mismatch")
			}
			return nil
		},
	}

	if server {
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
		cfg.ClientCAs = roots
	} else {
		cfg.RootCAs = roots
		cfg.ServerName = serverName
	}

	return cfg, nil
}

func controlTransportValidate(
	req controlTransportRequest,
) error {
	if req.Version != 1 ||
		!controlJournalIDPattern.MatchString(req.ID) {
		return errors.New("invalid request identity")
	}

	switch req.Action {
	case "ports-proxy":
		if _, err := decodePortProxy(req.Config); err != nil {
			return err
		}

	case "prepare":
		if len(req.Config) == 0 ||
			len(req.Config) > controlTransportLimit/2 {
			return errors.New("invalid configuration size")
		}
		if _, err := parseManagedPorts(req.Config); err != nil {
			return errors.New("invalid managed configuration")
		}

	case "apply", "verify", "rollback", "commit", "status", "ports-read":
		if len(req.Config) != 0 {
			return errors.New("unexpected configuration")
		}

	default:
		return errors.New("unsupported control action")
	}

	return nil
}

func controlTransportWrite(
	w io.Writer, value any,
) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	if len(data) == 0 ||
		len(data) > controlTransportLimit {
		return errors.New("message too large")
	}

	var header [4]byte
	binary.BigEndian.PutUint32(
		header[:], uint32(len(data)),
	)

	frame := make([]byte, 0, 4+len(data))
	frame = append(frame, header[:]...)
	frame = append(frame, data...)

	_, err = io.Copy(w, bytes.NewReader(frame))
	return err
}

func controlTransportRead(
	r io.Reader, value any,
) error {
	var header [4]byte

	if _, err := io.ReadFull(
		r, header[:],
	); err != nil {
		return err
	}

	size := binary.BigEndian.Uint32(header[:])

	if size == 0 || size > controlTransportLimit {
		return errors.New("invalid frame size")
	}

	data := make([]byte, int(size))

	if _, err := io.ReadFull(
		r, data,
	); err != nil {
		return err
	}

	if _, err := controlConfigObject(data); err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(value); err != nil {
		return err
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing data")
	}

	return nil
}

func controlTransportDeadline(
	ctx context.Context,
) time.Time {
	deadline := time.Now().Add(controlTransportTimeout)

	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		return d
	}
	return deadline
}

func controlTransportServe(
	ctx context.Context,
	raw net.Conn,
	cfg *tls.Config,
	handler controlTransportHandler,
) error {
	defer raw.Close()

	if cfg == nil || handler == nil {
		return errors.New("control server unavailable")
	}

	ctx, cancel := context.WithDeadline(
		ctx, controlTransportDeadline(ctx),
	)
	defer cancel()

	stop := context.AfterFunc(ctx, func() {
		raw.Close()
	})
	defer stop()

	if err := raw.SetDeadline(
		controlTransportDeadline(ctx),
	); err != nil {
		return err
	}

	conn := tls.Server(raw, cfg)

	if err := conn.HandshakeContext(ctx); err != nil {
		return err
	}

	var req controlTransportRequest

	if err := controlTransportRead(
		conn, &req,
	); err != nil {
		return err
	}

	response := controlTransportResponse{
		Version: 1,
		ID:      req.ID,
	}

	if err := controlTransportValidate(req); err != nil {
		response.Error = "invalid control request"
	} else if err := handler(ctx, req); err != nil {
		response.Error = "control operation failed"
	} else {
		response.OK = true
	}

	return controlTransportWrite(conn, response)
}

func controlTransportCall(
	ctx context.Context,
	address string,
	cfg *tls.Config,
	req controlTransportRequest,
) error {
	if cfg == nil {
		return errors.New("missing TLS configuration")
	}

	if err := controlTransportValidate(req); err != nil {
		return err
	}

	ctx, cancel := context.WithDeadline(
		ctx, controlTransportDeadline(ctx),
	)
	defer cancel()

	dialer := net.Dialer{
		Timeout: controlTransportTimeout,
	}

	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	defer raw.Close()

	stop := context.AfterFunc(ctx, func() {
		raw.Close()
	})
	defer stop()

	if err := raw.SetDeadline(
		controlTransportDeadline(ctx),
	); err != nil {
		return err
	}

	conn := tls.Client(raw, cfg)

	if err := conn.HandshakeContext(ctx); err != nil {
		return err
	}

	if err := controlTransportWrite(conn, req); err != nil {
		return err
	}

	var response controlTransportResponse

	if err := controlTransportRead(
		conn, &response,
	); err != nil {
		return err
	}

	if response.Version != 1 ||
		response.ID != req.ID {
		return errors.New("response identity mismatch")
	}

	if !response.OK {
		return errors.New("remote control operation rejected")
	}

	return nil
}

type controlResponseContextKey struct{}

func controlResponseContext(
	ctx context.Context,
	response *controlTransportResponse,
) context.Context {
	return context.WithValue(
		ctx,
		controlResponseContextKey{},
		response,
	)
}

func controlSetResponseData(
	ctx context.Context,
	data []byte,
) error {
	response, ok := ctx.Value(
		controlResponseContextKey{},
	).(*controlTransportResponse)

	if !ok || response == nil {
		return errors.New("response data unavailable")
	}

	if len(data) == 0 ||
		len(data) > controlTransportLimit/2 {
		return errors.New("invalid response data size")
	}

	response.Data = append([]byte(nil), data...)
	return nil
}

type controlResponseSinkKey struct{}

func controlWithResponseSink(
	ctx context.Context,
	sink *[]byte,
) context.Context {
	return context.WithValue(
		ctx,
		controlResponseSinkKey{},
		sink,
	)
}

func controlAcceptResponseData(
	ctx context.Context,
	data []byte,
) error {
	if len(data) > controlTransportLimit/2 {
		return errors.New("response data too large")
	}

	sink, ok := ctx.Value(
		controlResponseSinkKey{},
	).(*[]byte)

	if len(data) == 0 {
		if ok && sink != nil {
			*sink = nil
		}
		return nil
	}

	if !ok || sink == nil {
		return errors.New("unexpected response data")
	}

	*sink = append([]byte(nil), data...)
	return nil
}
