package telemetry

import (
	"testing"

	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/server"
)

func TestMuxAdapterClient(t *testing.T) {
	a, err := newMuxAdapter(
		"test", "tcp-tls", "client", 3,
	)
	if err != nil {
		t.Fatal(err)
	}

	a.clientStatus = func() multiplex.SupervisorStatus {
		return multiplex.SupervisorStatus{
			Desired: 4,
			Online:  3,
			Slots: []multiplex.SupervisorSlotStatus{
				{Online: true, Connections: 2},
				{Online: true, Connections: 1},
				{Online: true, Connections: 3},
				{Connecting: true, Failures: 2},
			},
		}
	}

	s := a.TelemetrySnapshot()

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	if s.State != "degraded" ||
		s.Sessions.Active != 3 ||
		*s.Sessions.Expected != 4 ||
		*s.Reconnects != 3 ||
		*s.Mappings != 3 {
		t.Fatalf("incorrect client snapshot: %+v", s)
	}

	if s.Traffic != nil ||
		s.RTTMillis != nil ||
		s.ActiveStreams != nil {
		t.Fatal("unsupported metric reported")
	}
}

func TestMuxAdapterServer(t *testing.T) {
	a, err := newMuxAdapter(
		"test", "tcp-tls", "server", 3,
	)
	if err != nil {
		t.Fatal(err)
	}

	a.serverStatus = func() []server.MuxNodeStatus {
		return []server.MuxNodeStatus{
			{
				NodeID: "node-1",
				Manager: multiplex.ManagerStatus{
					Sessions: 4,
					Active:   12,
				},
				Reserved:           1,
				AdmissionAvailable: 499,
			},
		}
	}

	s := a.TelemetrySnapshot()

	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}

	if s.State != "connected" ||
		s.Sessions.Active != 4 ||
		*s.ActiveStreams != 12 {
		t.Fatalf("incorrect server snapshot: %+v", s)
	}

	if s.Sessions.Expected != nil ||
		s.Reconnects != nil {
		t.Fatal("unknown metric reported")
	}

	a.serverStatus = func() []server.MuxNodeStatus {
		return nil
	}

	if a.TelemetrySnapshot().State != "disconnected" {
		t.Fatal("outage not detected")
	}
}

func TestMuxAdapterIdentity(t *testing.T) {
	a, err := newMuxAdapter(
		"test", "tcp-tls", "client", 1,
	)
	if err != nil {
		t.Fatal(err)
	}

	b, err := newMuxAdapter(
		"test", "tcp-tls", "client", 1,
	)
	if err != nil {
		t.Fatal(err)
	}

	if a.instanceID == b.instanceID {
		t.Fatal("runtime identity reused")
	}

	a.clientStatus = func() multiplex.SupervisorStatus {
		return multiplex.SupervisorStatus{
			Desired: 4,
		}
	}

	first := a.TelemetrySnapshot()
	second := a.TelemetrySnapshot()

	if first.InstanceID != second.InstanceID ||
		first.State != "starting" {
		t.Fatal("invalid runtime identity or state")
	}
}

func TestMuxAdapterNilRuntime(t *testing.T) {
	if _, err := NewMuxClientAdapter(
		nil, "test", "tcp-tls", 1,
	); err == nil {
		t.Fatal("nil client accepted")
	}

	if _, err := NewMuxServerAdapter(
		nil, "test", "tcp-tls", 1,
	); err == nil {
		t.Fatal("nil server accepted")
	}
}
