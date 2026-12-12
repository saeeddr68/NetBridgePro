package telemetry

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"netbridgepro/internal/client"
	"netbridgepro/internal/multiplex"
	"netbridgepro/internal/server"
	"netbridgepro/internal/trafficstats"
)

type MuxAdapter struct {
	trafficStatus func() trafficstats.Snapshot
	instanceID    string
	version       string
	transport     string
	role          string
	mappings      uint64
	clientStatus  func() multiplex.SupervisorStatus
	serverStatus  func() []server.MuxNodeStatus
}

var _ Provider = (*MuxAdapter)(nil)

func newMuxAdapter(
	version, transport, role string,
	mappings uint64,
) (*MuxAdapter, error) {
	if version == "" || transport == "" {
		return nil, errors.New("missing runtime identity")
	}

	var id [16]byte

	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}

	return &MuxAdapter{
		instanceID: hex.EncodeToString(id[:]),
		version:    version,
		transport:  transport,
		role:       role,
		mappings:   mappings,
	}, nil
}

func NewMuxClientAdapter(
	runtime *client.MuxClient,
	version, transport string,
	mappings uint64,
) (*MuxAdapter, error) {
	if runtime == nil {
		return nil, errors.New("nil MUX client")
	}

	a, err := newMuxAdapter(
		version, transport, "client", mappings,
	)
	if err != nil {
		return nil, err
	}

	a.clientStatus = runtime.Status
	a.trafficStatus = runtime.TrafficStatus
	return a, nil
}

func NewMuxServerAdapter(
	runtime *server.MuxServer,
	version, transport string,
	mappings uint64,
) (*MuxAdapter, error) {
	if runtime == nil {
		return nil, errors.New("nil MUX server")
	}

	a, err := newMuxAdapter(
		version, transport, "server", mappings,
	)
	if err != nil {
		return nil, err
	}

	a.serverStatus = runtime.Snapshot
	a.trafficStatus = runtime.TrafficStatus
	return a, nil
}

func uintPointer(v uint64) *uint64 {
	return &v
}

func muxState(active, expected uint64) string {
	if active == 0 {
		return "disconnected"
	}

	if expected > 0 && active < expected {
		return "degraded"
	}

	return "connected"
}

func (a *MuxAdapter) TelemetrySnapshot() Snapshot {
	s := Snapshot{
		Schema:      SchemaVersion,
		InstanceID:  a.instanceID,
		CoreVersion: a.version,
		Role:        a.role,
		Transport:   a.transport,
		Mode:        "mux",
		State:       "unknown",
		Mappings:    uintPointer(a.mappings),
	}

	var heartbeatSamples []multiplex.HeartbeatStatus
	var securitySamples []multiplex.SecurityStatus

	switch a.role {
	case "client":
		status := a.clientStatus()

		active := uint64(status.Online)
		expected := uint64(status.Desired)

		s.Sessions = &Sessions{
			Active:   active,
			Expected: uintPointer(expected),
		}

		s.State = muxState(active, expected)

		if len(status.Slots) == 0 && !status.Closed {
			s.State = "starting"
		}

		if status.Closed {
			s.State = "disconnected"
		}

		var attempts, failures, disconnects uint64
		var reconnects, connecting uint64

		for _, slot := range status.Slots {
			if slot.Online {
				securitySamples = append(
					securitySamples, slot.Security,
				)
			}
			if slot.Online && slot.Heartbeat != nil {
				heartbeatSamples = append(
					heartbeatSamples, *slot.Heartbeat,
				)
			}
			attempts += slot.Attempts
			failures += slot.Failures
			disconnects += slot.Disconnects

			if slot.Connections > 1 {
				reconnects += slot.Connections - 1
			}

			if slot.Connecting {
				connecting++
			}
		}

		s.Reconnects = uintPointer(reconnects)

		s.Extensions = []Metric{
			{
				Name:  "connection_attempts",
				Unit:  "count",
				Value: float64(attempts),
			},
			{
				Name:  "connection_failures",
				Unit:  "count",
				Value: float64(failures),
			},
			{
				Name:  "disconnects",
				Unit:  "count",
				Value: float64(disconnects),
			},
			{
				Name:  "connecting_sessions",
				Unit:  "count",
				Value: float64(connecting),
			},
		}

	case "server":
		nodes := a.serverStatus()

		var active, streams uint64
		var reserved, available uint64

		for _, node := range nodes {
			for _, detail := range node.Manager.Details {
				securitySamples = append(
					securitySamples, detail.Security,
				)
				heartbeatSamples = append(
					heartbeatSamples, detail.Heartbeat,
				)
			}
			active += uint64(node.Manager.Sessions)
			streams += uint64(node.Manager.Active)
			reserved += uint64(node.Reserved)
			available += uint64(node.AdmissionAvailable)
		}

		s.Sessions = &Sessions{
			Active: active,
		}

		s.ActiveStreams = uintPointer(streams)
		s.State = muxState(active, 0)

		s.Extensions = []Metric{
			{
				Name:  "enabled_nodes",
				Unit:  "count",
				Value: float64(len(nodes)),
			},
			{
				Name: "session_capacity",
				Unit: "count",
				Value: float64(
					len(nodes) * multiplex.MaxManagedSessions,
				),
			},
			{
				Name:  "reserved_streams",
				Unit:  "count",
				Value: float64(reserved),
			},
			{
				Name:  "admission_available",
				Unit:  "count",
				Value: float64(available),
			},
		}
	}

	if a.trafficStatus != nil {
		traffic := a.trafficStatus()

		s.Traffic = &Traffic{
			SentBytes:     traffic.SentBytes,
			ReceivedBytes: traffic.ReceivedBytes,
		}

		if a.role == "client" {
			s.ActiveStreams = uintPointer(
				traffic.ActiveStreams,
			)
		}

		s.Extensions = append(s.Extensions,
			Metric{
				Name:  "active_relays",
				Unit:  "count",
				Value: float64(traffic.ActiveStreams),
			},
			Metric{
				Name:  "started_relays",
				Unit:  "count",
				Value: float64(traffic.StartedStreams),
			},
			Metric{
				Name:  "completed_relays",
				Unit:  "count",
				Value: float64(traffic.CompletedStreams),
			},
			Metric{
				Name:  "failed_relays",
				Unit:  "count",
				Value: float64(traffic.FailedStreams),
			},
		)
	}

	if a.trafficStatus != nil {
		traffic := a.trafficStatus()

		s.Extensions = append(s.Extensions,
			Metric{Name: "relay_reset_errors", Unit: "count", Value: float64(traffic.ErrorReset)},
			Metric{Name: "relay_timeout_errors", Unit: "count", Value: float64(traffic.ErrorTimeout)},
			Metric{Name: "relay_cancelled_errors", Unit: "count", Value: float64(traffic.ErrorCancelled)},
			Metric{Name: "relay_closed_errors", Unit: "count", Value: float64(traffic.ErrorClosed)},
			Metric{Name: "relay_other_errors", Unit: "count", Value: float64(traffic.ErrorOther)},
		)
	}

	if s.Sessions != nil {
		s.Security = summarizeSecurity(
			securitySamples, s.Sessions.Active,
		)
	}

	s.CapturedAt = time.Now().UTC()
	applyHeartbeat(&s, heartbeatSamples, s.CapturedAt)
	return s
}
