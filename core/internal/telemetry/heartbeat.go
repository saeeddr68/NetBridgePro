package telemetry

import (
	"time"

	"netbridgepro/internal/multiplex"
)

// Heartbeat measurements are session-local.
// They are not lifetime traffic counters.
const heartbeatFreshness = 60 * time.Second

func applyHeartbeat(
	snapshot *Snapshot,
	samples []multiplex.HeartbeatStatus,
	now time.Time,
) {
	var total float64
	var minimum, maximum float64
	var fresh, healthy, pending, misses int
	var sent, received uint64

	for _, sample := range samples {
		sent += sample.Sent
		received += sample.Received
		misses += sample.Misses

		if sample.Pending {
			pending++
		}

		if sample.Healthy {
			healthy++
		}

		age := now.Sub(sample.LastPong)

		if !sample.Healthy ||
			sample.Received == 0 ||
			sample.LastPong.IsZero() ||
			sample.RTT <= 0 ||
			age < 0 ||
			age > heartbeatFreshness {
			continue
		}

		value := float64(sample.RTT) /
			float64(time.Millisecond)

		if fresh == 0 || value < minimum {
			minimum = value
		}

		if fresh == 0 || value > maximum {
			maximum = value
		}

		total += value
		fresh++
	}

	snapshot.RTTMillis = nil

	snapshot.Extensions = append(
		snapshot.Extensions,
		Metric{
			Name:  "heartbeat_sessions_observed",
			Unit:  "count",
			Value: float64(len(samples)),
		},
		Metric{
			Name:  "heartbeat_healthy_sessions",
			Unit:  "count",
			Value: float64(healthy),
		},
		Metric{
			Name:  "heartbeat_pending_sessions",
			Unit:  "count",
			Value: float64(pending),
		},
		Metric{
			Name:  "heartbeat_consecutive_misses_sum",
			Unit:  "count",
			Value: float64(misses),
		},
		Metric{
			Name:  "heartbeat_active_session_probes",
			Unit:  "count",
			Value: float64(sent),
		},
		Metric{
			Name:  "heartbeat_active_session_replies",
			Unit:  "count",
			Value: float64(received),
		},
		Metric{
			Name:  "heartbeat_fresh_rtt_samples",
			Unit:  "count",
			Value: float64(fresh),
		},
	)

	if fresh == 0 {
		return
	}

	average := total / float64(fresh)
	snapshot.RTTMillis = &average

	snapshot.Extensions = append(
		snapshot.Extensions,
		Metric{
			Name:  "heartbeat_rtt_min",
			Unit:  "ms",
			Value: minimum,
		},
		Metric{
			Name:  "heartbeat_rtt_max",
			Unit:  "ms",
			Value: maximum,
		},
	)
}
