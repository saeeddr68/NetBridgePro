package telemetry

import (
	"errors"
	"math"
	"time"
)

const SchemaVersion = 1

type Metric struct {
	Name  string  `json:"name"`
	Unit  string  `json:"unit"`
	Value float64 `json:"value"`
}

type Traffic struct {
	SentBytes     uint64 `json:"sent_bytes"`
	ReceivedBytes uint64 `json:"received_bytes"`
}

type Sessions struct {
	Active   uint64  `json:"active"`
	Expected *uint64 `json:"expected,omitempty"`
}

type Snapshot struct {
	Schema      int       `json:"schema"`
	InstanceID  string    `json:"instance_id"`
	CapturedAt  time.Time `json:"captured_at"`
	CoreVersion string    `json:"core_version"`
	Role        string    `json:"role"`
	Transport   string    `json:"transport"`
	Mode        string    `json:"mode"`
	Security    string    `json:"security,omitempty"`
	State       string    `json:"state"`

	Sessions      *Sessions `json:"sessions,omitempty"`
	ActiveStreams *uint64   `json:"active_streams,omitempty"`
	Traffic       *Traffic  `json:"traffic,omitempty"`
	RTTMillis     *float64  `json:"rtt_ms,omitempty"`
	Reconnects    *uint64   `json:"reconnects,omitempty"`
	Mappings      *uint64   `json:"mappings,omitempty"`

	Extensions []Metric `json:"extensions,omitempty"`
}

type Provider interface {
	TelemetrySnapshot() Snapshot
}

type Rates struct {
	SentBytesPerSecond     float64
	ReceivedBytesPerSecond float64
}

func (s Snapshot) Validate() error {
	if s.Schema != SchemaVersion {
		return errors.New("unsupported telemetry schema")
	}

	if s.InstanceID == "" || s.CapturedAt.IsZero() ||
		s.CoreVersion == "" || s.Transport == "" ||
		s.Mode == "" {
		return errors.New("incomplete telemetry identity")
	}

	if s.Role != "server" && s.Role != "client" {
		return errors.New("invalid telemetry role")
	}

	switch s.State {
	case "starting", "connected", "degraded",
		"disconnected", "stopping", "unknown":
	default:
		return errors.New("invalid telemetry state")
	}

	if s.RTTMillis != nil {
		v := *s.RTTMillis
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("invalid RTT")
		}
	}

	seen := make(map[string]bool)

	for _, m := range s.Extensions {
		if m.Name == "" || m.Unit == "" ||
			seen[m.Name] ||
			math.IsNaN(m.Value) ||
			math.IsInf(m.Value, 0) {
			return errors.New("invalid extension metric")
		}

		seen[m.Name] = true
	}

	return nil
}

func CalculateRates(previous, current Snapshot) (Rates, bool) {
	if previous.Validate() != nil ||
		current.Validate() != nil ||
		previous.InstanceID != current.InstanceID ||
		previous.Role != current.Role ||
		previous.Transport != current.Transport ||
		previous.Mode != current.Mode ||
		previous.Traffic == nil ||
		current.Traffic == nil {
		return Rates{}, false
	}

	elapsed := current.CapturedAt.Sub(
		previous.CapturedAt,
	).Seconds()

	if elapsed <= 0 ||
		current.Traffic.SentBytes <
			previous.Traffic.SentBytes ||
		current.Traffic.ReceivedBytes <
			previous.Traffic.ReceivedBytes {
		return Rates{}, false
	}

	return Rates{
		SentBytesPerSecond: float64(
			current.Traffic.SentBytes-
				previous.Traffic.SentBytes,
		) / elapsed,

		ReceivedBytesPerSecond: float64(
			current.Traffic.ReceivedBytes-
				previous.Traffic.ReceivedBytes,
		) / elapsed,
	}, true
}
