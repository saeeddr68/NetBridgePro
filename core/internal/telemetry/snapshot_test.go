package telemetry

import (
	"encoding/json"
	"testing"
	"time"
)

func sample() Snapshot {
	return Snapshot{
		Schema:      SchemaVersion,
		InstanceID:  "test-instance",
		CapturedAt:  time.Now(),
		CoreVersion: "test",
		Role:        "client",
		Transport:   "tcp-tls",
		Mode:        "mux",
		State:       "connected",
		Traffic: &Traffic{
			SentBytes:     1000,
			ReceivedBytes: 2000,
		},
	}
}

func TestTelemetryContract(t *testing.T) {
	s := sample()

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}

	var decoded Snapshot

	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}

	if err := decoded.Validate(); err != nil {
		t.Fatal(err)
	}

	if decoded.RTTMillis != nil ||
		decoded.ActiveStreams != nil {
		t.Fatal("unsupported metric became available")
	}
}

func TestTelemetryRates(t *testing.T) {
	a := sample()
	b := a

	b.CapturedAt = a.CapturedAt.Add(2 * time.Second)
	b.Traffic = &Traffic{
		SentBytes:     5000,
		ReceivedBytes: 10000,
	}

	rates, ok := CalculateRates(a, b)

	if !ok ||
		rates.SentBytesPerSecond != 2000 ||
		rates.ReceivedBytesPerSecond != 4000 {
		t.Fatalf("incorrect rates: %+v", rates)
	}
}

func TestTelemetryRejectReset(t *testing.T) {
	a := sample()
	b := a
	b.CapturedAt = a.CapturedAt.Add(time.Second)
	b.InstanceID = "restarted"

	if _, ok := CalculateRates(a, b); ok {
		t.Fatal("cross-instance rate accepted")
	}

	b.InstanceID = a.InstanceID
	b.Traffic = &Traffic{}

	if _, ok := CalculateRates(a, b); ok {
		t.Fatal("counter reset accepted")
	}
}

func TestTelemetryFutureTransport(t *testing.T) {
	s := sample()
	s.Transport = "quic"
	s.Mode = "native-streams"

	s.Extensions = []Metric{
		{
			Name:  "packet_loss",
			Unit:  "percent",
			Value: 0.5,
		},
	}

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTelemetryInvalidSchema(t *testing.T) {
	s := sample()
	s.Schema = 999

	if s.Validate() == nil {
		t.Fatal("unknown schema accepted")
	}
}
