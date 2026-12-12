package main

import "strings"

func polishMetricLabel(name string) string {
	labels := map[string]string{
		"active_relays":                    "Active relays",
		"started_relays":                   "Started relays",
		"completed_relays":                 "Completed relays",
		"failed_relays":                    "Failed relays",
		"relay_reset_errors":               "Reset / broken pipe",
		"relay_timeout_errors":             "Timeout errors",
		"relay_cancelled_errors":           "Cancelled relays",
		"relay_closed_errors":              "Closed connection errors",
		"relay_other_errors":               "Other relay errors",
		"connection_attempts":              "Connection attempts",
		"connection_failures":              "Connection failures",
		"disconnects":                      "Session disconnects",
		"connecting_sessions":              "Connecting sessions",
		"heartbeat_sessions_observed":      "Heartbeat sessions",
		"heartbeat_healthy_sessions":       "Healthy sessions",
		"heartbeat_pending_sessions":       "Pending heartbeats",
		"heartbeat_fresh_rtt_samples":      "Fresh RTT samples",
		"heartbeat_active_session_probes":  "Heartbeat probes",
		"heartbeat_active_session_replies": "Heartbeat replies",
		"heartbeat_consecutive_misses_sum": "Consecutive misses",
		"heartbeat_rtt_min":                "Minimum RTT",
		"heartbeat_rtt_max":                "Maximum RTT",
	}

	if label, ok := labels[name]; ok {
		return label
	}

	return strings.ReplaceAll(name, "_", " ")
}

func polishAllSessionsHealthy(s Snapshot) bool {
	if s.State != "connected" ||
		s.Sessions == nil ||
		s.Sessions.Active == 0 ||
		s.RTTMillis == nil {
		return false
	}

	active := s.Sessions.Active

	if s.Sessions.Expected != nil &&
		active != *s.Sessions.Expected {
		return false
	}

	var observed, healthy, fresh float64 = -1, -1, -1

	for _, metric := range s.Extensions {
		switch metric.Name {
		case "heartbeat_sessions_observed":
			observed = metric.Value
		case "heartbeat_healthy_sessions":
			healthy = metric.Value
		case "heartbeat_fresh_rtt_samples":
			fresh = metric.Value
		}
	}

	return observed == float64(active) &&
		healthy == float64(active) &&
		fresh == float64(active)
}
