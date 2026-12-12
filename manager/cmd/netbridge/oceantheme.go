package main

import (
	"io"
	"os"
	"regexp"
	"strings"
)

const (
	oceanReset  = "\x1b[0m"
	oceanCyan   = "\x1b[96m"
	oceanGreen  = "\x1b[92m"
	oceanYellow = "\x1b[93m"
	oceanRed    = "\x1b[91m"
	oceanGray   = "\x1b[90m"
	oceanWhite  = "\x1b[97m"
)

var oceanOption = regexp.MustCompile(
	`^([0-9]{2})([. ]+[^\r\n]+)$`,
)

type oceanWriter struct {
	out io.Writer
}

func oceanTerminal(out *os.File) io.Writer {
	info, err := out.Stat()
	if err != nil ||
		info.Mode()&os.ModeCharDevice == 0 ||
		os.Getenv("TERM") == "dumb" {
		return out
	}

	if _, disabled := os.LookupEnv("NO_COLOR"); disabled {
		return out
	}

	return oceanWriter{out: out}
}

func oceanPaint(color, value string) string {
	return color + value + oceanReset
}

func oceanLine(line string) string {
	trimmed := strings.TrimSpace(line)

	if trimmed == "" {
		return line
	}

	if strings.Contains(trimmed, "NETBRIDGE PRO") {
		return oceanPaint(oceanCyan, line)
	}

	if strings.HasPrefix(trimmed, "NBP2-") || strings.HasPrefix(trimmed, "NBP1-") {
		return oceanPaint(oceanGreen, line)
	}
	if trimmed == "Auto Start: Enabled" || strings.HasPrefix(trimmed, "[PK]") {
		return oceanPaint(oceanGreen, line)
	}
	if strings.HasPrefix(trimmed, "[PASS]") {
		return oceanPaint(oceanGreen, line)
	}
	if strings.HasPrefix(trimmed, "[CONNECTED]") {
		return oceanPaint(oceanGreen, line)
	}
	if strings.HasPrefix(trimmed, "[ERROR]") {
		return oceanPaint(oceanRed, line)
	}
	if strings.HasPrefix(trimmed, "[INFO]") {
		return oceanPaint(oceanWhite, line)
	}
	if strings.HasPrefix(trimmed, "[DEBUG]") {
		return oceanPaint(oceanGray, line)
	}
	if strings.HasPrefix(trimmed, "[WAIT]") || strings.HasPrefix(trimmed, "[WARN]") || strings.HasPrefix(trimmed, "[UNKNOWN]") {
		return oceanPaint(oceanYellow, line)
	}
	if strings.HasPrefix(trimmed, "[FAIL]") {
		return oceanPaint(oceanRed, line)
	}
	if trimmed == version {
		return oceanPaint(oceanGreen, line)
	}

	if trimmed == "DEVELOPMENT PREVIEW" {
		return oceanPaint(oceanYellow, line)
	}

	if strings.HasPrefix(trimmed, "===") ||
		strings.HasSuffix(trimmed, "===") {
		return oceanPaint(oceanCyan, line)
	}

	if match := oceanOption.FindStringSubmatch(line); match != nil {
		color := oceanWhite
		label := strings.ToLower(match[2])

		switch {
		case match[1] == "00":
			color = oceanGray
		case strings.Contains(label, "uninstall"),
			strings.Contains(label, "remove port"),
			strings.Contains(label, "stop tunnel"):
			color = oceanRed
		case strings.Contains(label, "update"):
			color = oceanGreen
		}

		return oceanPaint(oceanCyan, match[1]) +
			oceanPaint(color, match[2])
	}

	if strings.HasPrefix(trimmed, "Select an option:") ||
		strings.HasPrefix(trimmed, "Select option:") {
		return oceanPaint(oceanGreen, line)
	}

	if strings.HasPrefix(trimmed, "Invalid option") ||
		trimmed == "Not implemented yet." {
		return oceanPaint(oceanYellow, line)
	}

	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "failed"), strings.Contains(lower, "connection refused"), strings.HasPrefix(lower, "error:"):
		return oceanPaint(oceanRed, line)
	case strings.Contains(lower, "successful"), strings.Contains(lower, "verified successfully"), strings.HasSuffix(lower, " : up"):
		return oceanPaint(oceanGreen, line)
	case strings.Contains(lower, "unavailable"), strings.HasPrefix(lower, "warning:"), strings.HasPrefix(lower, "no tunnel installed"):
		return oceanPaint(oceanYellow, line)
	}

	return line
}

func (w oceanWriter) Write(p []byte) (int, error) {
	lines := strings.Split(string(p), "\n")

	for i := range lines {
		lines[i] = oceanLine(lines[i])
	}

	output := strings.Join(lines, "\n")
	n, err := io.WriteString(w.out, output)

	if err != nil {
		return 0, err
	}

	if n != len(output) {
		return 0, io.ErrShortWrite
	}

	return len(p), nil
}
