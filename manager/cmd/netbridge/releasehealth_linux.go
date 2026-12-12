package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func releaseLinuxServiceSample(
	unit string,
	binary string,
) (releaseProcessSample, error) {
	var sample releaseProcessSample

	if unit != "netbridge.service" ||
		binary != "/usr/local/bin/netbridge-core" {
		return sample, fmt.Errorf("unsupported service identity")
	}

	if os.Geteuid() != 0 {
		return sample, fmt.Errorf("root required")
	}

	if err := managedTrustedFile(binary, true); err != nil {
		return sample, err
	}

	readState := func() (map[string]string, error) {
		ctx, cancel := context.WithTimeout(
			context.Background(), 10*time.Second,
		)
		defer cancel()

		data, err := exec.CommandContext(
			ctx, "/usr/bin/systemctl",
			"show", unit,
			"-p", "LoadState",
			"-p", "ActiveState",
			"-p", "SubState",
			"-p", "MainPID",
			"-p", "NRestarts",
			"-p", "FragmentPath",
			"-p", "DropInPaths",
			"-p", "NeedDaemonReload",
		).Output()

		if err != nil {
			return nil, err
		}

		values := make(map[string]string)

		for _, line := range strings.Split(
			strings.TrimSpace(string(data)), "\n",
		) {
			key, value, ok := strings.Cut(line, "=")

			if !ok {
				return nil, fmt.Errorf("invalid systemd response")
			}

			if _, exists := values[key]; exists {
				return nil, fmt.Errorf("duplicate systemd property")
			}

			values[key] = value
		}

		if values["LoadState"] != "loaded" ||
			values["FragmentPath"] !=
				"/etc/systemd/system/netbridge.service" ||
			values["DropInPaths"] != "" ||
			values["NeedDaemonReload"] != "no" {
			return nil, fmt.Errorf("unexpected systemd unit state")
		}

		return values, nil
	}

	before, err := readState()

	if err != nil {
		return sample, err
	}

	sample.ActiveState = before["ActiveState"]
	sample.SubState = before["SubState"]

	sample.PID, err = strconv.Atoi(before["MainPID"])

	if err != nil || sample.PID <= 1 {
		return sample, fmt.Errorf("invalid service PID")
	}

	sample.Restarts, err = strconv.Atoi(before["NRestarts"])

	if err != nil || sample.Restarts < 0 {
		return sample, fmt.Errorf("invalid restart count")
	}

	disk, err := readReleaseBuildArtifact(binary)

	if err != nil {
		return sample, err
	}

	sample.DiskSHA256 = releaseDataDigest(disk)

	processPath := filepath.Join(
		"/proc", strconv.Itoa(sample.PID), "exe",
	)

	process, err := os.Open(processPath)

	if err != nil {
		return sample, err
	}

	defer process.Close()

	info, err := process.Stat()

	if err != nil {
		return sample, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() != int64(len(disk)) {
		return sample, fmt.Errorf("unexpected process executable")
	}

	hash := sha256.New()

	n, err := io.Copy(
		hash,
		io.LimitReader(process, int64(len(disk))+1),
	)

	if err != nil || n != int64(len(disk)) {
		return sample, fmt.Errorf("process executable read failed")
	}

	sample.ProcessSHA256 = fmt.Sprintf("%x", hash.Sum(nil))

	after, err := readState()

	if err != nil {
		return sample, err
	}

	for key, value := range before {
		if after[key] != value {
			return sample, fmt.Errorf("service changed during inspection")
		}
	}

	return sample, nil
}
