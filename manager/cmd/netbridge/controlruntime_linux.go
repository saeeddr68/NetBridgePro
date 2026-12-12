package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const controlNativeCore = "/usr/local/bin/netbridge-core"
const controlNativeConfig = "/etc/netbridge/config.json"
const controlNativeUnit = "netbridge.service"
const controlNativeSystemctl = "/usr/bin/systemctl"

type controlRuntimeRunner func(
	context.Context, string, ...string,
) (string, error)

type controlRuntimeSample struct {
	PID      int
	Restarts uint64
	Active   string
	SubState string
}

type controlNativeRuntime struct {
	core      string
	config    string
	systemctl string
	unit      string
	run       controlRuntimeRunner
	interval  time.Duration
	samples   int
}

func controlRuntimeTrustedPath(
	path string, directory bool,
) error {
	if !filepath.IsAbs(path) ||
		filepath.Clean(path) != path {
		return errors.New("invalid trusted path")
	}

	info, err := os.Lstat(path)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSymlink != 0 ||
		info.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe path permissions")
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return errors.New("path is not root owned")
	}

	if directory {
		if !info.IsDir() {
			return errors.New("directory required")
		}
	} else {
		if !info.Mode().IsRegular() ||
			stat.Nlink != 1 {
			return errors.New("regular file required")
		}
	}

	return nil
}

func controlRuntimeTrustedParents(
	path string,
) error {
	dir := filepath.Dir(path)

	for {
		if err := controlRuntimeTrustedPath(
			dir, true,
		); err != nil {
			return err
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}

		dir = parent
	}
}

func controlRuntimeCommand(
	ctx context.Context,
	name string, args ...string,
) (string, error) {
	ctx, cancel := context.WithTimeout(
		ctx, 20*time.Second,
	)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)

	cmd.Env = []string{
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C",
		"LC_ALL=C",
		"SYSTEMD_COLORS=0",
		"SYSTEMD_PAGER=cat",
	}

	output, err := cmd.Output()

	if err != nil {
		return "", fmt.Errorf(
			"native runtime command failed: %w", err,
		)
	}

	if len(output) > 65536 {
		return "", errors.New("runtime output too large")
	}

	return string(output), nil
}

func newControlNativeRuntime() (
	*controlNativeRuntime, error,
) {
	if os.Geteuid() != 0 {
		return nil, errors.New("root required")
	}

	for _, path := range []string{
		controlNativeCore,
		controlNativeConfig,
		controlNativeSystemctl,
	} {
		if err := controlRuntimeTrustedParents(
			path,
		); err != nil {
			return nil, err
		}

		if err := controlRuntimeTrustedPath(
			path, false,
		); err != nil {
			return nil, err
		}
	}

	info, err := os.Lstat(controlNativeConfig)
	if err != nil {
		return nil, err
	}

	if info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("configuration is not private")
	}

	return &controlNativeRuntime{
		core:      controlNativeCore,
		config:    controlNativeConfig,
		systemctl: controlNativeSystemctl,
		unit:      controlNativeUnit,
		run:       controlRuntimeCommand,
		interval:  time.Second,
		samples:   5,
	}, nil
}

func controlRuntimeParseSample(
	output string,
) (controlRuntimeSample, error) {
	var sample controlRuntimeSample

	values := make(map[string]string)

	for _, line := range strings.Split(
		strings.TrimSpace(output), "\n",
	) {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return sample, errors.New("invalid service state")
		}

		if _, exists := values[key]; exists {
			return sample, errors.New("duplicate service property")
		}

		values[key] = value
	}

	pid, err := strconv.Atoi(values["MainPID"])
	if err != nil || pid <= 1 {
		return sample, errors.New("invalid service PID")
	}

	restarts, err := strconv.ParseUint(
		values["NRestarts"], 10, 64,
	)
	if err != nil {
		return sample, errors.New("invalid restart count")
	}

	sample = controlRuntimeSample{
		PID:      pid,
		Restarts: restarts,
		Active:   values["ActiveState"],
		SubState: values["SubState"],
	}

	if sample.Active != "active" ||
		sample.SubState != "running" {
		return sample, errors.New("service is not running")
	}

	return sample, nil
}

func (r *controlNativeRuntime) sample(
	ctx context.Context,
) (controlRuntimeSample, error) {
	var sample controlRuntimeSample

	output, err := r.run(
		ctx, r.systemctl,
		"show", r.unit,
		"--property=MainPID",
		"--property=NRestarts",
		"--property=ActiveState",
		"--property=SubState",
		"--no-pager",
	)

	if err != nil {
		return sample, err
	}

	return controlRuntimeParseSample(output)
}

func (r *controlNativeRuntime) Validate(
	ctx context.Context, path string,
) error {
	if filepath.Dir(path) != filepath.Dir(r.config) {
		return errors.New("unexpected validation directory")
	}

	if err := controlRuntimeTrustedPath(
		path, false,
	); err != nil {
		return err
	}

	_, err := r.run(
		ctx, r.core,
		"validate-mvp",
		"--config", path,
	)

	return err
}

func (r *controlNativeRuntime) Activate(
	ctx context.Context,
) error {
	if err := r.Validate(ctx, r.config); err != nil {
		return err
	}

	_, err := r.run(
		ctx, r.systemctl,
		"restart", r.unit,
	)

	return err
}

func (r *controlNativeRuntime) Health(
	ctx context.Context,
) error {
	if r.samples < 2 ||
		r.interval <= 0 {
		return errors.New("invalid health policy")
	}

	first, err := r.sample(ctx)
	if err != nil {
		return err
	}

	for i := 1; i < r.samples; i++ {
		timer := time.NewTimer(r.interval)

		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}

		current, err := r.sample(ctx)
		if err != nil {
			return err
		}

		if current.PID != first.PID ||
			current.Restarts != first.Restarts {
			return errors.New("service process is unstable")
		}
	}

	return nil
}

func (r *controlNativeRuntime) hooks() controlConfigHooks {
	return controlConfigHooks{
		Validate: r.Validate,
		Activate: r.Activate,
		Health:   r.Health,
	}
}

// Construction only. This function does not start,
// restart or modify the installed service.
func newNativeControlConfigBackend(
	stateDir string,
) (*controlConfigBackend, error) {
	if err := controlRuntimeTrustedParents(
		stateDir,
	); err != nil {
		return nil, err
	}

	if err := controlRuntimeTrustedPath(
		stateDir, true,
	); err != nil {
		return nil, err
	}

	info, err := os.Lstat(stateDir)
	if err != nil {
		return nil, err
	}

	if info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state directory is not private")
	}

	runtime, err := newControlNativeRuntime()
	if err != nil {
		return nil, err
	}

	return newControlConfigBackend(
		stateDir,
		runtime.config,
		runtime.hooks(),
	)
}
