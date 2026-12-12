package main

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var rc3622Stamp = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} `)

var rc3621Secret = regexp.MustCompile(`(?i)NBP[12]-[A-Za-z0-9_=-]+|(?:token|password|secret|private.key|authorization)\s*[:=].*`)

type rc3621Entry struct {
	Message   string `json:"MESSAGE"`
	Priority  string `json:"PRIORITY"`
	Timestamp string `json:"__REALTIME_TIMESTAMP"`
}

func rc3621Format(line, filter string) (string, bool) {
	var e rc3621Entry
	if json.Unmarshal([]byte(line), &e) != nil || e.Message == "" {
		return "", false
	}
	priority, err := strconv.Atoi(e.Priority)
	if err != nil {
		priority = -1
	}
	m := strings.ToLower(e.Message)
	level := "INFO"
	if priority < 0 || priority > 7 {
		level = "UNKNOWN"
	} else if priority <= 3 {
		level = "ERROR"
	} else if priority == 4 {
		level = "WARN"
	} else if priority == 7 {
		level = "DEBUG"
	}
	// Structured MUX events take precedence over generic stdout priority.
	fields := strings.Fields(m)
	event := ""
	mux := false
	for _, f := range fields {
		if f == "netbridge_mux" {
			mux = true
		}
		if strings.HasPrefix(f, "event=") {
			event = strings.TrimPrefix(f, "event=")
		}
	}
	if level != "ERROR" && level != "WARN" && mux {
		switch event {
		case "connected", "reconnected":
			level = "CONNECTED"
		case "disconnected", "reconnecting":
			level = "WARN"
		}
	}
	if level != "ERROR" && (strings.HasPrefix(m, "error:") || strings.HasPrefix(m, "[error]")) {
		level = "ERROR"
	}
	if level != "ERROR" && (strings.HasPrefix(m, "warning:") || strings.HasPrefix(m, "[warn]")) {
		level = "WARN"
	}
	// Future cores may emit a small common JSON event envelope.
	var structured struct {
		Level string `json:"level"`
		Event string `json:"event"`
	}
	if json.Unmarshal([]byte(e.Message), &structured) == nil {
		switch strings.ToLower(structured.Level) {
		case "error", "critical", "fatal":
			level = "ERROR"
		case "warn", "warning":
			if level != "ERROR" {
				level = "WARN"
			}
		}
		if level != "ERROR" && level != "WARN" && (structured.Event == "connection.established" || structured.Event == "connection.reestablished") {
			level = "CONNECTED"
		}
	}
	if filter == "03" && level != "ERROR" || filter == "04" && level != "WARN" {
		return "", false
	}
	if filter == "05" && !strings.Contains(m, "connect") && !strings.Contains(m, "mux") && !strings.Contains(m, "handshake") && !strings.HasPrefix(structured.Event, "connection.") {
		return "", false
	}
	msg := rc3621Secret.ReplaceAllString(e.Message, "[REDACTED]")
	if mux {
		msg = rc3622Stamp.ReplaceAllString(msg, "")
	}
	if strings.Contains(msg, "PRIVATE KEY") {
		msg = "[REDACTED private key material]"
	}
	msg = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, msg)
	rr := []rune(msg)
	if len(rr) > 2048 {
		msg = string(rr[:2048]) + "... [truncated]"
	}
	stamp := "--:--:--"
	if n, err := strconv.ParseInt(e.Timestamp, 10, 64); err == nil {
		stamp = time.UnixMicro(n).UTC().Format("01-02 15:04:05")
	}
	return fmt.Sprintf("[%s] %s | %s", level, stamp, msg), true
}
func rc3621Print(out io.Writer, data, filter string) {
	n := 0
	for _, line := range strings.Split(data, "\n") {
		if s, ok := rc3621Format(line, filter); ok {
			fmt.Fprintln(out, s)
			n++
		}
	}
	if n == 0 {
		fmt.Fprintln(out, map[string]string{"03": "No error events found in scanned records.", "04": "No warning events found in scanned records.", "05": "No connection events found in scanned records.", "01": "No readable events found."}[filter])
	}
}
