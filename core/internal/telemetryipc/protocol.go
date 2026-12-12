package telemetryipc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"netbridgepro/internal/telemetry"
)

const (
	Version        = 1
	SocketPath     = "/run/netbridge-telemetry/core.sock"
	MaxRequest     = 256
	MaxResponse    = 64 * 1024
	RequestTimeout = 2 * time.Second
	MaxConcurrent  = 8
)

type Request struct {
	Version int    `json:"version"`
	Action  string `json:"action"`
}

type Response struct {
	Version  int                 `json:"version"`
	OK       bool                `json:"ok"`
	Snapshot *telemetry.Snapshot `json:"snapshot,omitempty"`
	Error    string              `json:"error,omitempty"`
}

func decodeRequest(r io.Reader) (Request, error) {
	var req Request

	data, err := io.ReadAll(
		io.LimitReader(r, MaxRequest+1),
	)

	if err != nil {
		return req, err
	}

	if len(data) == 0 || len(data) > MaxRequest {
		return req, errors.New("invalid request size")
	}

	dec := json.NewDecoder(bytes.NewReader(data))

	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return req, errors.New("invalid request object")
	}

	seen := make(map[string]bool)

	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return req, err
		}

		key, ok := keyToken.(string)

		if !ok || seen[key] {
			return req, errors.New("duplicate request field")
		}

		seen[key] = true

		switch key {
		case "version":
			err = dec.Decode(&req.Version)
		case "action":
			err = dec.Decode(&req.Action)
		default:
			return req, errors.New("unknown request field")
		}

		if err != nil {
			return req, err
		}
	}

	token, err = dec.Token()

	if err != nil || token != json.Delim('}') {
		return req, errors.New("invalid request ending")
	}

	if _, err := dec.Token(); err != io.EOF {
		return req, errors.New("trailing request data")
	}

	if req.Version != Version ||
		req.Action != "snapshot" {
		return req, errors.New("unsupported request")
	}

	return req, nil
}

func writeResponse(w io.Writer, response Response) error {
	data, err := json.Marshal(response)

	if err != nil {
		return err
	}

	if len(data) > MaxResponse {
		return errors.New("response too large")
	}

	n, err := w.Write(data)

	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}

	return err
}

func handle(conn net.Conn, provider telemetry.Provider) {
	defer conn.Close()

	if err := conn.SetDeadline(
		time.Now().Add(RequestTimeout),
	); err != nil {
		return
	}

	if _, err := decodeRequest(conn); err != nil {
		_ = writeResponse(conn, Response{
			Version: Version,
			Error:   "invalid request",
		})
		return
	}

	snapshot := provider.TelemetrySnapshot()

	if err := snapshot.Validate(); err != nil {
		_ = writeResponse(conn, Response{
			Version: Version,
			Error:   "telemetry unavailable",
		})
		return
	}

	_ = writeResponse(conn, Response{
		Version:  Version,
		OK:       true,
		Snapshot: &snapshot,
	})
}
