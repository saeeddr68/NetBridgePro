package telemetry

import (
	"fmt"

	"netbridgepro/internal/multiplex"
)

func summarizeSecurity(
	samples []multiplex.SecurityStatus,
	active uint64,
) string {
	if active == 0 ||
		uint64(len(samples)) != active {
		return ""
	}

	first := samples[0]

	for _, sample := range samples {
		if sample.Version == "" ||
			sample.CipherSuite == "" ||
			sample.ALPN == "" ||
			!sample.PeerVerified {
			return ""
		}
	}

	for _, sample := range samples[1:] {
		if sample != first {
			return "Verified TLS (mixed session parameters)"
		}
	}

	resumed := "full handshake"

	if first.Resumed {
		resumed = "resumed"
	}

	return fmt.Sprintf(
		"%s | %s | peer verified | %s | %s",
		first.Version,
		first.CipherSuite,
		first.ALPN,
		resumed,
	)
}
