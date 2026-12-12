package telemetry

import (
	"strings"
	"testing"

	"netbridgepro/internal/multiplex"
)

func TestFinalSecuritySummary(t *testing.T) {
	s := multiplex.SecurityStatus{
		Version:      "TLS 1.3",
		CipherSuite:  "TLS_AES_128_GCM_SHA256",
		ALPN:         "netbridge-mux/1",
		PeerVerified: true,
	}

	samples := []multiplex.SecurityStatus{s, s}

	got := summarizeSecurity(samples, 2)

	if !strings.Contains(got, "TLS 1.3") ||
		!strings.Contains(got, "peer verified") ||
		!strings.Contains(got, s.CipherSuite) {
		t.Fatalf("unexpected summary: %s", got)
	}

	if summarizeSecurity(samples, 4) != "" {
		t.Fatal("incomplete session coverage accepted")
	}

	samples[1].CipherSuite = "TLS_AES_256_GCM_SHA384"

	if !strings.Contains(
		summarizeSecurity(samples, 2), "mixed",
	) {
		t.Fatal("mixed security parameters not reported")
	}

	samples[1].PeerVerified = false

	if summarizeSecurity(samples, 2) != "" {
		t.Fatal("unverified session accepted")
	}

	if summarizeSecurity(nil, 0) != "" {
		t.Fatal("offline security reported")
	}
}
