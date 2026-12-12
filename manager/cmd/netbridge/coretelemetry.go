package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const coreTelemetrySocket = "/run/netbridge-telemetry/core.sock"

const coreTelemetryMaxResponse = 64 * 1024

type coreTelemetryResponse struct {
	Version  int       `json:"version"`
	OK       bool      `json:"ok"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
	Error    string    `json:"error,omitempty"`
}

func decodeCoreTelemetry(
	data []byte,
	now time.Time,
) (Snapshot, error) {
	var empty Snapshot
	var response coreTelemetryResponse

	if len(data) == 0 ||
		len(data) > coreTelemetryMaxResponse {
		return empty, errors.New("invalid telemetry size")
	}

	decoder := json.NewDecoder(bytes.NewReader(data))

	if err := decoder.Decode(&response); err != nil {
		return empty, err
	}

	var trailing any

	if err := decoder.Decode(&trailing); err != io.EOF {
		return empty, errors.New("trailing telemetry data")
	}

	if response.Version != 1 ||
		!response.OK ||
		response.Snapshot == nil {
		return empty, errors.New("telemetry unavailable")
	}

	snapshot := *response.Snapshot

	if err := snapshot.Validate(); err != nil {
		return empty, err
	}

	age := now.Sub(snapshot.CapturedAt)

	if age > 5*time.Second ||
		age < -time.Second {
		return empty, errors.New("stale telemetry")
	}

	return snapshot, nil
}

func coreTelemetryServicePID(
	run commandRunner,
) (int, error) {
	data, err := run(
		"systemctl", "show", nativeServiceName,
		"-p", "MainPID",
		"-p", "ActiveState",
		"-p", "SubState",
	)

	if err != nil {
		return 0, err
	}

	fields := make(map[string]string)

	for _, line := range strings.Split(data, "\n") {
		key, value, ok := strings.Cut(line, "=")

		if ok {
			fields[key] = strings.TrimSpace(value)
		}
	}

	pid, err := strconv.Atoi(fields["MainPID"])

	if err != nil || pid <= 0 ||
		fields["ActiveState"] != "active" ||
		fields["SubState"] != "running" {
		return 0, errors.New("native core is not running")
	}

	return pid, nil
}

func readCoreTelemetry(
	run commandRunner,
) (Snapshot, error) {
	pid, err := coreTelemetryServicePID(run)

	if err != nil {
		return Snapshot{}, err
	}

	snapshot, err := queryCoreTelemetry(pid)

	if err != nil {
		return Snapshot{}, err
	}

	current, err := coreTelemetryServicePID(run)

	if err != nil || current != pid {
		return Snapshot{}, errors.New(
			"core changed during telemetry query",
		)
	}

	return snapshot, nil
}

func telemetryBytes(value uint64) string {
	return fmt.Sprintf(
		"%.2f MiB", float64(value)/1048576,
	)
}

func telemetryUint(value *uint64) string {
	if value == nil {
		return "Unavailable"
	}

	return strconv.FormatUint(*value, 10)
}

func printCoreTelemetry(
	out io.Writer,
	s Snapshot,
	previous *Snapshot,
	technical bool,
) {
	serverRow(out, "Tunnel state", strings.ToUpper(s.State))
	serverRow(out, "Core version", s.CoreVersion)
	serverRow(out, "Transport", s.Transport)
	serverRow(out, "Mode", s.Mode)

	security := s.Security
	if security == "" {
		security = "Unavailable"
	}

	serverRow(out, "Security", security)

	sessions := "Unavailable"

	if s.Sessions != nil {
		sessions = strconv.FormatUint(
			s.Sessions.Active, 10,
		)

		if s.Sessions.Expected != nil {
			sessions += "/" + strconv.FormatUint(
				*s.Sessions.Expected, 10,
			)
		}
	}

	serverRow(out, "Sessions", sessions)
	serverRow(out, "Active streams", telemetryUint(s.ActiveStreams))
	serverRow(out, "Reconnects", telemetryUint(s.Reconnects))
	serverRow(out, "Mappings", telemetryUint(s.Mappings))

	rtt := "Unavailable"

	if s.RTTMillis != nil {
		rtt = fmt.Sprintf("%.2f ms", *s.RTTMillis)
	}

	serverRow(out, "Heartbeat RTT", rtt)

	if s.Traffic != nil {
		serverRow(
			out, "Sent payload",
			telemetryBytes(s.Traffic.SentBytes),
		)

		serverRow(
			out, "Received payload",
			telemetryBytes(s.Traffic.ReceivedBytes),
		)
	} else {
		serverRow(out, "Traffic", "Unavailable")
	}

	sentRate, receivedRate := "Unavailable", "Unavailable"

	if previous != nil {
		if rates, ok := CalculateRates(*previous, s); ok {
			sentRate = fmt.Sprintf(
				"%.2f Mbps",
				rates.SentBytesPerSecond*8/1000000,
			)

			receivedRate = fmt.Sprintf(
				"%.2f Mbps",
				rates.ReceivedBytesPerSecond*8/1000000,
			)
		}
	}

	serverRow(out, "Send rate", sentRate)
	serverRow(out, "Receive rate", receivedRate)

	if technical {
		uiRule(out)
		serverRow(out, "Instance", s.InstanceID)
		serverRow(out, "Schema", strconv.Itoa(s.Schema))
		serverRow(
			out, "Captured",
			s.CapturedAt.Format(time.RFC3339),
		)

		for _, metric := range s.Extensions {
			serverRow(
				out, polishMetricLabel(metric.Name),
				fmt.Sprintf("%.2f %s", metric.Value, metric.Unit),
			)
		}
	}
}

func showCoreTelemetry(
	out io.Writer,
	run commandRunner,
	technical bool,
) {
	uiRule(out)
	fmt.Fprintln(out, "CORE TELEMETRY")

	snapshot, err := readCoreTelemetry(run)

	if err != nil {
		fmt.Fprintln(
			out,
			"[INFO] Core telemetry unavailable",
		)
		fmt.Fprintln(
			out,
			"[INFO] Live connectivity: not verified",
		)
		return
	}

	previous := snapshot

	time.Sleep(time.Second)

	current, sampleErr := readCoreTelemetry(run)

	if sampleErr != nil {
		fmt.Fprintln(out, "[INFO] Second telemetry sample unavailable")
		printCoreTelemetry(out, previous, nil, technical)
		return
	}

	printCoreTelemetry(out, current, &previous, technical)
}

func liveCoreTelemetry(
	out io.Writer,
	run commandRunner,
	scanner *bufio.Scanner,
) {
	var previous *Snapshot

	done := make(chan struct{})

	go func() {
		defer close(done)
		scanner.Scan()
	}()

	for sample := 1; ; sample++ {
		select {
		case <-done:
			return
		default:
		}

		clearMenuScreen(out)
		uiHeading(out, "LIVE MONITORING")

		fmt.Fprintf(out, "Sample %d | Press ENTER to stop\n", sample)
		uiRule(out)

		current, err := readCoreTelemetry(run)

		if err != nil {
			fmt.Fprintln(out, "[INFO] Core telemetry unavailable")
			previous = nil
		} else {
			printCoreTelemetry(out, current, previous, false)
			previous = &current
		}

		uiRule(out)
		fmt.Fprintln(out, "Press ENTER to return to Tunnel Status")

		timer := time.NewTimer(time.Second)

		select {
		case <-done:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func testCoreTelemetryHealth(
	out io.Writer,
	run commandRunner,
) {
	var instance string
	passed := true

	for i := 1; i <= 5; i++ {
		s, err := readCoreTelemetry(run)

		if err != nil {
			fmt.Fprintf(
				out, "[FAIL] Sample %d: unavailable\n", i,
			)
			passed = false
		} else {
			healthy := polishAllSessionsHealthy(s)

			if instance != "" && instance != s.InstanceID {
				healthy = false
			}

			instance = s.InstanceID

			if healthy {
				fmt.Fprintf(
					out, "[PASS] Sample %d: core connected\n", i,
				)
			} else {
				fmt.Fprintf(
					out, "[INFO] Sample %d: health not confirmed\n", i,
				)
				passed = false
			}
		}

		if i < 5 {
			time.Sleep(time.Second)
		}
	}

	if passed {
		fmt.Fprintln(out, "[PASS] Core telemetry health")
	} else {
		fmt.Fprintln(out, "[INFO] Core health not confirmed")
	}

	fmt.Fprintln(
		out,
		"[INFO] End-to-end application traffic: not tested",
	)
}
