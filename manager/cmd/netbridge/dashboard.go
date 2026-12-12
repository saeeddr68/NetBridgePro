package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

func resourceRow(out io.Writer, label, value string, used, total float64) {
	if total <= 0 {
		serverRow(out, label, value+" (N/A)")
		return
	}
	p := used / total * 100
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	n := int(p/5 + 0.5)
	serverRow(out, label, fmt.Sprintf("[%s%s] %5.1f%% %s", strings.Repeat("#", n), strings.Repeat("-", 20-n), p, value))
}
func cpuCounters(data string) (uint64, uint64, bool) {
	f := strings.Fields(strings.Split(data, "\n")[0])
	if len(f) < 9 || f[0] != "cpu" {
		return 0, 0, false
	}
	var total, idle uint64
	for i := 1; i <= 8; i++ {
		v, e := strconv.ParseUint(f[i], 10, 64)
		if e != nil {
			return 0, 0, false
		}
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	return total, idle, true
}
func sampleCPU(run commandRunner) (float64, bool) {
	a, e := run("cat", "/proc/stat")
	if e != nil {
		return 0, false
	}
	t, i, ok := cpuCounters(a)
	if !ok {
		return 0, false
	}
	time.Sleep(250 * time.Millisecond)
	b, e := run("cat", "/proc/stat")
	if e != nil {
		return 0, false
	}
	u, j, ok := cpuCounters(b)
	if !ok || u <= t || j < i || j-i > u-t {
		return 0, false
	}
	return 100 * float64((u-t)-(j-i)) / float64(u-t), true
}
