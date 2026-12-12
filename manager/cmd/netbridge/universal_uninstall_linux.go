package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const universalOldHash = "423849399ed1d63a52766a31dc19b76d08eae029600c2a4483182e4d1b4d89cb"

const universalProductionUnit = "netbridge-production.service"

const universalProductionCore = "/usr/local/bin/netbridge-production"

const universalProductionConfig = "/etc/netbridge-production"

const universalProductionFragment = "/etc/systemd/system/netbridge-production.service"

type universalPlan struct {
	Paths    []string
	Units    []string
	Retained []string
}

func init() {
	universalScan = universalLinuxScan
	universalRemove = universalLinuxRemove
}

func universalPresent(p string) (bool, error) {
	_, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func universalSafeTree(p string) error {
	if err := rc34SafeTree(p); err != nil {
		return err
	}

	root, err := os.Lstat(p)
	if err != nil {
		return err
	}

	base, ok := root.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("missing file identity: %s", p)
	}

	return filepath.WalkDir(p, func(
		path string,
		d os.DirEntry,
		err error,
	) error {
		if err != nil {
			return err
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		st, ok := info.Sys().(*syscall.Stat_t)

		if !ok || st.Uid != 0 || st.Dev != base.Dev {
			return fmt.Errorf("unsafe ownership or filesystem: %s", path)
		}

		if info.Mode().IsRegular() && st.Nlink != 1 {
			return fmt.Errorf("hard link refused: %s", path)
		}

		return nil
	})
}

func universalVerifyHash(p, expected string) error {
	if err := universalSafeTree(p); err != nil {
		return err
	}

	hash, err := fileDigest(p)
	if err != nil {
		return err
	}

	if hash != expected {
		return fmt.Errorf("unrecognized binary: %s", p)
	}

	return nil
}

func universalKnownCopies() map[string]string {
	return map[string]string{
		"/root/netbridge-telemetry-final/netbridge-core-amd64": "d5fbb0343dba1bef5ad0b5ec697759fac57670ccc12b8fad34a20cd2e28417d6",
		"/root/netbridge-stage169/netbridge":                   universalOldHash,

		"/root/netbridge-stage168.4/netbridge-stripped": universalOldHash,

		"/root/netbridge-stage167-20261208-121901/netbridge": "1e9184cb47dae4df62388ae0fe2cc7faada1f15b0ffe10a7f61ebce3c408c1b0",

		"/root/netbridge-update/netbridge-before-performance": "fabe7234f359782fc8cb8f8ce7002fd4a7cfa4d90dfd288ec4eb5217876c828f",

		"/root/netbridge-update/netbridge-linux-amd64": "cd67cb4854400ee4294f3ec23772b2db17846a2046d19c80c0b324aba9797e98",

		"/root/netbridge-v1-lab.zSPfEZoy/netbridge-linux-amd64": "49a0adb685e07a0f4877cf3ca01a252e20ef14ef9462d0781100ae99dae320b0",

		"/root/netbridge-v1-install.MsvdrDVU/bin/netbridge-core-linux-amd64": "5d44ace2c0050762f883e3baefe074d32a94d27249862e706c0e42f45e399cea",

		"/root/netbridge-v1-install.MsvdrDVU/bin/netbridge-linux-amd64": "d1d63e2637561f8536d6f88f69f529488ed9b06a71d8fb1c5ea3dff9b5c71df2",

		"/root/netbridge-telemetry-final/netbridge-telemetry-final-amd64": "3cd24530a7145c4b0e8e69aa62416973ccc8d9e1404eb96dc8067299e0a874d9",

		"/root/netbridge-telemetry-final/netbridge-clean-menu-amd64": "510a7181f3b553dddf572d32834cbe1adbaecc99772da4d4947bf15de0c793b0",
	}
}

func universalBuildPlan() (universalPlan, error) {
	var p universalPlan

	if os.Geteuid() != 0 {
		return p, fmt.Errorf("root required")
	}

	m, err := rc34Fields(universalProductionUnit)
	if err != nil {
		return p, err
	}

	coreExists, err := universalPresent(universalProductionCore)
	if err != nil {
		return p, err
	}

	if coreExists {
		if err := universalVerifyHash(
			universalProductionCore,
			universalOldHash,
		); err != nil {
			return p, err
		}
		p.Paths = append(p.Paths, universalProductionCore)
	}

	if m["LoadState"] != "not-found" {
		if !coreExists ||
			m["FragmentPath"] != universalProductionFragment ||
			!strings.Contains(
				m["ExecStart"],
				"path="+universalProductionCore+" ;",
			) {
			return p, fmt.Errorf("production ownership not verified")
		}

		extra, err := rc34System(
			"show", universalProductionUnit,
			"-p", "DropInPaths", "--value",
		)

		if err != nil || strings.TrimSpace(extra) != "" {
			return p, fmt.Errorf("unexpected production drop-ins")
		}

		if m["MainPID"] != "" && m["MainPID"] != "0" {
			hash, err := fileDigest(
				"/proc/" + m["MainPID"] + "/exe",
			)
			if err != nil || hash != universalOldHash {
				return p, fmt.Errorf("running production identity mismatch")
			}
		}

		p.Units = append(p.Units, universalProductionUnit)
	}

	for _, path := range []string{
		universalProductionConfig,
		universalProductionFragment,
	} {
		exists, err := universalPresent(path)
		if err != nil {
			return p, err
		}
		if !exists {
			continue
		}

		if !coreExists {
			p.Retained = append(p.Retained, path)
			continue
		}

		if err := universalSafeTree(path); err != nil {
			return p, err
		}

		p.Paths = append(p.Paths, path)
	}

	for path, hash := range universalKnownCopies() {
		exists, err := universalPresent(path)
		if err != nil {
			return p, err
		}
		if !exists {
			continue
		}

		if err := universalVerifyHash(path, hash); err != nil {
			p.Retained = append(p.Retained, path)
			continue
		}

		p.Paths = append(p.Paths, path)
	}

	for _, path := range []string{
		"/etc/netbridge",
		"/etc/netbridge-mux",
		"/etc/netbridge-control",
		"/var/lib/netbridge",
		"/var/lib/netbridge-control",
		"/var/lib/netbridge-operation",
		"/var/lib/netbridge-v1-install.MsvdrDVU",
		"/run/netbridge-control",
		"/run/netbridge-telemetry",
		"/usr/local/bin/netbridge-core",
		"/usr/local/bin/netbridge",
	} {
		exists, err := universalPresent(path)
		if err != nil {
			return p, err
		}
		if exists {
			p.Retained = append(p.Retained, path)
		}
	}

	sort.Strings(p.Paths)
	sort.Strings(p.Units)
	sort.Strings(p.Retained)

	return p, nil
}

func universalPrintPlan(out io.Writer, p universalPlan) {
	for _, u := range p.Units {
		fmt.Fprintln(out, "[STOP]", u)
	}
	for _, path := range p.Paths {
		fmt.Fprintln(out, "[BACKUP + REMOVE]", path)
	}
	for _, path := range p.Retained {
		fmt.Fprintln(out, "[RETAINED]", path)
	}

	fmt.Fprintf(out, "Verified removal paths: %d\n", len(p.Paths))
	fmt.Fprintf(out, "Verified service units: %d\n", len(p.Units))
}

func universalLinuxScan(out io.Writer) error {
	p, err := universalBuildPlan()
	if err != nil {
		return err
	}

	universalPrintPlan(out, p)

	fmt.Fprintln(out, "\nOther NetBridge-named artifacts:")

	for _, base := range []string{
		"/root", "/etc", "/var/lib",
		"/usr/local/bin", "/opt", "/run",
	} {
		entries, err := os.ReadDir(base)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}

		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, "netbridge") ||
				strings.HasPrefix(name, "nbp-") {
				fmt.Fprintln(
					out, "[DISCOVERED]",
					filepath.Join(base, name),
				)
			}
		}
	}

	return nil
}

func universalProtectedState() (string, error) {
	return rc34System(
		"show",
		"x-ui.service",
		"nginx.service",
		"ssh.service",
		"-p", "Id",
		"-p", "ActiveState",
		"-p", "MainPID",
		"-p", "NRestarts",
	)
}

func universalBackup(
	out io.Writer,
	p universalPlan,
) (string, error) {
	if err := nativeTrustedDirectory("/root"); err != nil {
		return "", err
	}

	dir, err := os.MkdirTemp(
		"/root", "nbp-recovery-",
	)
	if err != nil {
		return "", err
	}

	archive := filepath.Join(dir, "recovery.tar")

	args := []string{
		"-cf", archive, "-C", "/",
		"--one-file-system",
	}

	for _, path := range p.Paths {
		args = append(args, strings.TrimPrefix(path, "/"))
	}

	if _, err := runCommand("/usr/bin/tar", args...); err != nil {
		return dir, err
	}

	if err := os.Chmod(archive, 0600); err != nil {
		return dir, err
	}

	if _, err := runCommand(
		"/usr/bin/tar", "-df", archive, "-C", "/",
	); err != nil {
		return dir, fmt.Errorf("backup comparison failed: %w", err)
	}

	hash, err := fileDigest(archive)
	if err != nil {
		return dir, err
	}

	if err := os.WriteFile(
		filepath.Join(dir, "SHA256SUMS"),
		[]byte(hash+"  recovery.tar\n"),
		0600,
	); err != nil {
		return dir, err
	}

	verified, err := fileDigest(archive)
	if err != nil || verified != hash {
		return dir, fmt.Errorf("backup digest verification failed")
	}

	fmt.Fprintln(out, "[PASS] Recovery archive:", archive)
	fmt.Fprintln(out, "[PASS] Backup SHA256:", hash)

	return dir, nil
}

func universalLinuxRemove(out io.Writer) error {
	layout := nativeLinuxLayout()

	return nativeWithInstallLock(
		layout.LockPath,
		func() error {
			p, err := universalBuildPlan()
			if err != nil {
				return err
			}

			if len(p.Paths) == 0 && len(p.Units) == 0 {
				fmt.Fprintln(out, "[SKIP] No verified legacy targets")
				return nil
			}

			before, err := universalProtectedState()
			if err != nil {
				return err
			}

			backup, err := universalBackup(out, p)
			if err != nil {
				return fmt.Errorf("backup failed: %s: %w", backup, err)
			}

			for _, u := range p.Units {
				state, err := rc34System(
					"show", u,
					"-p", "ActiveState",
					"-p", "UnitFileState",
				)
				if err != nil {
					return err
				}

				if err := os.WriteFile(
					filepath.Join(backup, u+".state"),
					[]byte(state), 0600,
				); err != nil {
					return err
				}

				if _, err := rc34System("stop", u); err != nil {
					return err
				}

				m, err := rc34Fields(u)
				if err != nil {
					return err
				}

				if m["MainPID"] != "0" ||
					m["ControlPID"] != "0" ||
					(m["ActiveState"] != "inactive" &&
						m["ActiveState"] != "failed") {
					return fmt.Errorf("shutdown unconfirmed: %s", u)
				}

				if _, err := rc34System("disable", u); err != nil {
					return err
				}

				fmt.Fprintln(out, "[PASS] Stopped:", u)
			}

			for _, path := range p.Paths {
				if err := universalSafeTree(path); err != nil {
					return err
				}

				if err := rc36RemoveCounted(out, path); err != nil {
					return err
				}
			}

			if _, err := rc34System("daemon-reload"); err != nil {
				return err
			}

			for _, u := range p.Units {
				m, err := rc34Fields(u)
				if err != nil {
					return err
				}
				if m["LoadState"] != "not-found" {
					return fmt.Errorf("service still present: %s", u)
				}
			}

			after, err := universalProtectedState()
			if err != nil {
				return err
			}

			if before != after {
				return fmt.Errorf("protected service state changed")
			}

			fmt.Fprintln(out, "[PASS] Protected services unchanged")
			fmt.Fprintln(out, "[KEPT] Recovery archive:", backup)

			for _, path := range p.Retained {
				fmt.Fprintln(out, "[RETAINED]", path)
			}

			return nil
		},
	)
}

func universalIntegratedRemove(
	out io.Writer,
	complete bool,
) error {
	return executeReviewedUninstall(out, complete)
}
