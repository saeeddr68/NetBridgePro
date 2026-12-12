package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func telemetryFixture(now time.Time) Snapshot {
	active := uint64(12)
	expected := uint64(4)
	rtt := 110.0

	return Snapshot{
		Schema:      SchemaVersion,
		InstanceID:  "test-instance",
		CapturedAt:  now,
		CoreVersion: "test",
		Role:        "client",
		Transport:   "tcp-tls",
		Mode:        "mux",
		State:       "connected",
		Sessions: &Sessions{
			Active:   4,
			Expected: &expected,
		},
		ActiveStreams: &active,
		RTTMillis:     &rtt,
		Traffic: &Traffic{
			SentBytes:     1000,
			ReceivedBytes: 2000,
		},
	}
}

func TestCoreTelemetryDecode(t *testing.T) {
	now := time.Now()
	s := telemetryFixture(now)

	data, err := json.Marshal(coreTelemetryResponse{
		Version:  1,
		OK:       true,
		Snapshot: &s,
	})

	if err != nil {
		t.Fatal(err)
	}

	decoded, err := decodeCoreTelemetry(data, now)

	if err != nil ||
		decoded.InstanceID != s.InstanceID {
		t.Fatalf("valid telemetry rejected: %v", err)
	}

	if _, err := decodeCoreTelemetry(
		data, now.Add(time.Minute),
	); err == nil {
		t.Fatal("stale telemetry accepted")
	}

	if _, err := decodeCoreTelemetry(
		append(data, []byte("{}")...), now,
	); err == nil {
		t.Fatal("trailing data accepted")
	}
}

func TestCoreTelemetryRatesAndReset(t *testing.T) {
	first := telemetryFixture(time.Now())
	second := telemetryFixture(
		first.CapturedAt.Add(time.Second),
	)

	second.Traffic.SentBytes += 125000
	second.Traffic.ReceivedBytes += 250000

	var out bytes.Buffer

	printCoreTelemetry(&out, second, &first, false)

	for _, value := range []string{
		"1.00 Mbps",
		"2.00 Mbps",
		"4/4",
		"110.00 ms",
	} {
		if !strings.Contains(out.String(), value) {
			t.Fatalf("missing output: %s", value)
		}
	}

	second.InstanceID = "restarted"

	if _, ok := CalculateRates(first, second); ok {
		t.Fatal("rate calculated across restart")
	}
}

func TestCoreTelemetryOptionalMetrics(t *testing.T) {
	s := telemetryFixture(time.Now())

	s.Traffic = nil
	s.RTTMillis = nil
	s.Sessions = nil
	s.ActiveStreams = nil

	var out bytes.Buffer

	printCoreTelemetry(&out, s, nil, false)

	if !strings.Contains(
		out.String(), "Unavailable",
	) {
		t.Fatal("missing metrics hidden")
	}

	if strings.Contains(out.String(), "0.00 ms") {
		t.Fatal("missing RTT reported as zero")
	}
}
