package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type telemetryResourceSample struct {
	pid     uint64
	cpu     uint64
	started uint64
	at      time.Time
	valid   bool
}

func parseResourceSample(data string, at time.Time) telemetryResourceSample {
	values := make(map[string]string)

	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			values[k] = strings.TrimSpace(v)
		}
	}

	pid, pErr := strconv.ParseUint(values["MainPID"], 10, 64)
	cpu, cErr := strconv.ParseUint(values["CPUUsageNSec"], 10, 64)
	started, sErr := strconv.ParseUint(
		values["ActiveEnterTimestampMonotonic"], 10, 64,
	)

	return telemetryResourceSample{
		pid:     pid,
		cpu:     cpu,
		started: started,
		at:      at,
		valid: pErr == nil &&
			cErr == nil &&
			sErr == nil &&
			pid > 0 &&
			cpu != ^uint64(0) &&
			started > 0 &&
			values["ActiveState"] == "active" &&
			values["SubState"] == "running",
	}
}

func telemetryCPUPercent(a, b telemetryResourceSample) (float64, bool) {
	elapsed := b.at.Sub(a.at)

	if !a.valid || !b.valid ||
		a.pid != b.pid ||
		a.started != b.started ||
		b.cpu < a.cpu ||
		elapsed <= 0 {
		return 0, false
	}

	return float64(b.cpu-a.cpu) /
		float64(elapsed.Nanoseconds()) * 100, true
}

func telemetryUptime(now, started uint64) (time.Duration, bool) {
	if started == 0 || now < started {
		return 0, false
	}

	delta := now - started

	if delta > uint64((1<<63-1)/1000) {
		return 0, false
	}

	return time.Duration(delta) * time.Microsecond, true
}

func formatTelemetryUptime(d time.Duration) string {
	seconds := int64(d / time.Second)

	days := seconds / 86400
	hours := (seconds % 86400) / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60

	return fmt.Sprintf(
		"%dd %02dh %02dm %02ds",
		days, hours, minutes, secs,
	)
}

func sampleTelemetryResources(
	run commandRunner,
	unit string,
) telemetryResourceSample {
	data, err := run(
		"systemctl", "show", unit,
		"-p", "MainPID",
		"-p", "ActiveState",
		"-p", "SubState",
		"-p", "CPUUsageNSec",
		"-p", "ActiveEnterTimestampMonotonic",
	)

	if err != nil {
		return telemetryResourceSample{}
	}

	return parseResourceSample(data, time.Now())
}

func showTelemetryResources(
	out io.Writer,
	run commandRunner,
	unit string,
) {
	first := sampleTelemetryResources(run, unit)

	if !first.valid {
		serverRow(out, "CPU Usage", "Unavailable")
		serverRow(out, "Service Uptime", "Unavailable")
		return
	}

	time.Sleep(time.Second)

	second := sampleTelemetryResources(run, unit)

	cpu, ok := telemetryCPUPercent(first, second)

	if ok {
		serverRow(
			out, "CPU Usage",
			fmt.Sprintf("%.2f%% (one CPU = 100%%)", cpu),
		)
	} else {
		serverRow(out, "CPU Usage", "Unavailable")
	}

	if !second.valid {
		serverRow(out, "Service Uptime", "Unavailable")
		return
	}

	now, err := telemetryMonotonicMicros()

	if err == nil {
		if uptime, ok := telemetryUptime(now, second.started); ok {
			serverRow(
				out, "Service Uptime",
				formatTelemetryUptime(uptime),
			)
			return
		}
	}

	serverRow(out, "Service Uptime", "Unavailable")
}
