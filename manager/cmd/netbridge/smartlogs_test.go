package main

import (
	"strings"
	"testing"
)

func TestRC3621LogFilter(t *testing.T) {
	line := `{"MESSAGE":"connection failed token=abc","PRIORITY":"3","__REALTIME_TIMESTAMP":"1000000"}`
	s, ok := rc3621Format(line, "03")
	if !ok || strings.Contains(s, "abc") || !strings.Contains(s, "[ERROR]") {
		t.Fatal(s)
	}
	if _, ok := rc3621Format(line, "04"); ok {
		t.Fatal("wrong filter")
	}
	if _, ok := rc3621Format(line, "05"); !ok {
		t.Fatal("connection missing")
	}
}

func TestRC3622StructuredEvents(t *testing.T) {
	for _, tc := range []struct {
		msg, priority, filter, want string
		ok                          bool
	}{
		{"netbridge_mux slot=1 event=connected cause=none", "6", "05", "[CONNECTED]", true},
		{"netbridge_mux slot=1 event=disconnected", "6", "04", "[WARN]", true},
		{"netbridge_mux slot=1 event=connected", "3", "03", "[ERROR]", true},
		{"Starting MUX server", "6", "01", "[INFO]", true},
		{"error: TLS handshake failed", "6", "03", "[ERROR]", true},
		{"ordinary message", "bad", "01", "[UNKNOWN]", true},
	} {
		line := `{"MESSAGE":"` + tc.msg + `","PRIORITY":"` + tc.priority + `"}`
		got, ok := rc3621Format(line, tc.filter)
		if ok != tc.ok || !strings.Contains(got, tc.want) {
			t.Fatalf("%s: %s %v", tc.msg, got, ok)
		}
	}
}

func TestRC3622FutureProtocol(t *testing.T) {
	line := `{"MESSAGE":"{\"level\":\"info\",\"event\":\"connection.established\",\"protocol\":\"quic\"}","PRIORITY":"6"}`
	got, ok := rc3621Format(line, "05")
	if !ok || !strings.Contains(got, "[CONNECTED]") {
		t.Fatal(got)
	}
}
