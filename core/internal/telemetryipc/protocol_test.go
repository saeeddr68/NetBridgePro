package telemetryipc

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"netbridgepro/internal/telemetry"
)

type testProvider struct{}

func (testProvider) TelemetrySnapshot() telemetry.Snapshot {
	return telemetry.Snapshot{
		Schema:      telemetry.SchemaVersion,
		InstanceID:  "test-instance",
		CapturedAt:  time.Now().UTC(),
		CoreVersion: "test",
		Role:        "server",
		Transport:   "tcp-tls",
		Mode:        "mux",
		State:       "connected",
	}
}

func TestIPCValidRequest(t *testing.T) {
	req, err := decodeRequest(strings.NewReader(
		`{"version":1,"action":"snapshot"}`,
	))

	if err != nil || req.Action != "snapshot" {
		t.Fatalf("valid request rejected: %v", err)
	}
}

func TestIPCRejectInvalidRequests(t *testing.T) {
	cases := []string{
		"",
		"{}",
		"null",
		"[]",
		`{"version":2,"action":"snapshot"}`,
		`{"version":1,"action":"restart"}`,
		`{"version":1,"action":"configure"}`,
		`{"version":1,"action":"snapshot","extra":1}`,
		`{"version":1,"version":1,"action":"snapshot"}`,
		`{"version":1,"action":"snapshot","action":"snapshot"}`,
		`{"Version":1,"action":"snapshot"}`,
		`{"version":1,"action":"snapshot"} {}`,
		strings.Repeat("x", MaxRequest+1),
	}

	for _, value := range cases {
		if _, err := decodeRequest(
			strings.NewReader(value),
		); err == nil {
			t.Fatalf("invalid request accepted: %q", value)
		}
	}
}

func TestIPCResponse(t *testing.T) {
	snapshot := testProvider{}.TelemetrySnapshot()

	var buffer bytes.Buffer

	err := writeResponse(&buffer, Response{
		Version:  Version,
		OK:       true,
		Snapshot: &snapshot,
	})

	if err != nil {
		t.Fatal(err)
	}

	var decoded Response

	if err := json.Unmarshal(
		buffer.Bytes(), &decoded,
	); err != nil {
		t.Fatal(err)
	}

	if !decoded.OK ||
		decoded.Version != Version ||
		decoded.Snapshot == nil {
		t.Fatal("invalid IPC response")
	}

	if err := decoded.Snapshot.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestIPCOversizedResponse(t *testing.T) {
	var buffer bytes.Buffer

	err := writeResponse(&buffer, Response{
		Version: Version,
		Error:   strings.Repeat("x", MaxResponse+1),
	})

	if err == nil || buffer.Len() != 0 {
		t.Fatal("oversized response accepted")
	}
}
