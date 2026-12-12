package main

import "testing"

func TestPolishSessionHealth(t *testing.T) {
	expected := uint64(4)
	rtt := float64(83)

	s := Snapshot{
		State: "connected",
		Sessions: &Sessions{
			Active:   4,
			Expected: &expected,
		},
		RTTMillis: &rtt,
		Extensions: []Metric{
			{Name: "heartbeat_sessions_observed", Value: 4},
			{Name: "heartbeat_healthy_sessions", Value: 4},
			{Name: "heartbeat_fresh_rtt_samples", Value: 4},
		},
	}

	if !polishAllSessionsHealthy(s) {
		t.Fatal("healthy sessions rejected")
	}

	s.Extensions[2].Value = 3

	if polishAllSessionsHealthy(s) {
		t.Fatal("incomplete RTT coverage accepted")
	}

	s.Extensions[2].Value = 4
	s.Sessions.Active = 3

	if polishAllSessionsHealthy(s) {
		t.Fatal("missing session accepted")
	}

	s.Sessions.Active = 4
	s.Extensions = nil

	if polishAllSessionsHealthy(s) {
		t.Fatal("missing metrics accepted")
	}
}

func TestPolishMetricLabel(t *testing.T) {
	if polishMetricLabel("relay_timeout_errors") != "Timeout errors" {
		t.Fatal("incorrect label")
	}

	if polishMetricLabel("future_transport_metric") != "future transport metric" {
		t.Fatal("future metric unsupported")
	}
}
