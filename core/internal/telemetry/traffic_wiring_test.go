package telemetry

import (
	"testing"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/trafficstats"
)

func TestTelemetryTrafficWiring(t *testing.T) {
	a, err := newMuxAdapter(
		"test", "tcp-tls", "client", 3,
	)

	if err != nil {
		t.Fatal(err)
	}

	a.clientStatus = func() multiplex.SupervisorStatus {
		return multiplex.SupervisorStatus{
			Desired: 4,
			Online:  4,
		}
	}

	a.trafficStatus = func() trafficstats.Snapshot {
		return trafficstats.Snapshot{
			SentBytes:        123456,
			ReceivedBytes:    987654,
			ActiveStreams:    12,
			StartedStreams:   20,
			CompletedStreams: 7,
			FailedStreams:    1,
		}
	}

	s := a.TelemetrySnapshot()

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	if s.Traffic == nil ||
		s.Traffic.SentBytes != 123456 ||
		s.Traffic.ReceivedBytes != 987654 {
		t.Fatal("incorrect traffic snapshot")
	}

	if s.ActiveStreams == nil ||
		*s.ActiveStreams != 12 {
		t.Fatal("incorrect active stream count")
	}

	if len(s.Extensions) != 20 {
		t.Fatal("missing relay metrics")
	}
}
