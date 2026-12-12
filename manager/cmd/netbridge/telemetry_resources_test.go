package main

import (
	"testing"
	"time"
)

func TestCompletionCPUPercent(t *testing.T) {
	now := time.Now()

	a := telemetryResourceSample{
		pid:     100,
		cpu:     1000000000,
		started: 100,
		at:      now,
		valid:   true,
	}

	b := a
	b.cpu += 250000000
	b.at = now.Add(time.Second)

	got, ok := telemetryCPUPercent(a, b)

	if !ok || got != 25 {
		t.Fatalf("cpu=%v valid=%v", got, ok)
	}

	b.pid++

	if _, ok := telemetryCPUPercent(a, b); ok {
		t.Fatal("process replacement accepted")
	}

	b = a
	b.at = now.Add(time.Second)
	b.cpu = 0

	if _, ok := telemetryCPUPercent(a, b); ok {
		t.Fatal("counter reset accepted")
	}
}

func TestCompletionUptime(t *testing.T) {
	got, ok := telemetryUptime(61000000, 1000000)

	if !ok || got != time.Minute {
		t.Fatalf("uptime=%v valid=%v", got, ok)
	}

	if _, ok := telemetryUptime(100, 200); ok {
		t.Fatal("future start accepted")
	}

	d := 25*time.Hour + 2*time.Minute + 3*time.Second

	if formatTelemetryUptime(d) != "1d 01h 02m 03s" {
		t.Fatal("incorrect uptime formatting")
	}
}

func TestCompletionResourceSample(t *testing.T) {
	data := "MainPID=100\n" +
		"ActiveState=active\n" +
		"SubState=running\n" +
		"CPUUsageNSec=1000000\n" +
		"ActiveEnterTimestampMonotonic=500000\n"

	s := parseResourceSample(data, time.Now())

	if !s.valid || s.pid != 100 || s.cpu != 1000000 {
		t.Fatalf("invalid sample: %+v", s)
	}

	if parseResourceSample("MainPID=0", time.Now()).valid {
		t.Fatal("invalid service accepted")
	}
}
