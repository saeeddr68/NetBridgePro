package telemetry

import (
	"testing"
	"time"

	"netbridgepro/internal/multiplex"
)

func TestTelemetryHeartbeatAverage(t *testing.T) {
	now := time.Now()

	samples := []multiplex.HeartbeatStatus{
		{
			Healthy:  true,
			Received: 1,
			LastPong: now.Add(-time.Second),
			RTT:      100 * time.Millisecond,
		},
		{
			Healthy:  true,
			Received: 2,
			LastPong: now.Add(-2 * time.Second),
			RTT:      200 * time.Millisecond,
		},
		{
			Healthy:  true,
			Received: 1,
			LastPong: now.Add(-2 * time.Minute),
			RTT:      900 * time.Millisecond,
		},
		{
			Healthy:  false,
			Received: 1,
			LastPong: now,
			RTT:      800 * time.Millisecond,
		},
	}

	var s Snapshot

	applyHeartbeat(&s, samples, now)

	if s.RTTMillis == nil || *s.RTTMillis != 150 {
		t.Fatalf("incorrect RTT: %+v", s)
	}

	metrics := make(map[string]float64)

	for _, metric := range s.Extensions {
		metrics[metric.Name] = metric.Value
	}

	if metrics["heartbeat_rtt_min"] != 100 ||
		metrics["heartbeat_rtt_max"] != 200 ||
		metrics["heartbeat_fresh_rtt_samples"] != 2 {
		t.Fatalf("incorrect heartbeat metrics: %+v", metrics)
	}
}

func TestTelemetryHeartbeatUnavailable(t *testing.T) {
	now := time.Now()

	cases := []multiplex.HeartbeatStatus{
		{},
		{Healthy: true},
		{
			Healthy:  true,
			Received: 1,
			RTT:      time.Second,
			LastPong: now.Add(time.Second),
		},
		{
			Healthy:  true,
			Received: 1,
			RTT:      time.Second,
			LastPong: now.Add(-time.Hour),
		},
	}

	for _, sample := range cases {
		var s Snapshot

		applyHeartbeat(
			&s,
			[]multiplex.HeartbeatStatus{sample},
			now,
		)

		if s.RTTMillis != nil {
			t.Fatal("invalid RTT accepted")
		}
	}
}

func TestTelemetryClientHeartbeatAdapter(t *testing.T) {
	a, err := newMuxAdapter(
		"test", "tcp-tls", "client", 3,
	)
	if err != nil {
		t.Fatal(err)
	}

	a.clientStatus = func() multiplex.SupervisorStatus {
		return multiplex.SupervisorStatus{
			Desired: 4,
			Online:  1,
			Slots: []multiplex.SupervisorSlotStatus{
				{
					Online: true,
					Heartbeat: &multiplex.HeartbeatStatus{
						Healthy:  true,
						Received: 1,
						RTT:      125 * time.Millisecond,
						LastPong: time.Now(),
					},
				},
				{
					Online: false,
					Heartbeat: &multiplex.HeartbeatStatus{
						Healthy:  true,
						Received: 1,
						RTT:      900 * time.Millisecond,
						LastPong: time.Now(),
					},
				},
			},
		}
	}

	s := a.TelemetrySnapshot()

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	if s.RTTMillis == nil || *s.RTTMillis != 125 {
		t.Fatal("offline heartbeat affected RTT")
	}
}
