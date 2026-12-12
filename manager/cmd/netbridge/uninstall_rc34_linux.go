//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var rc34PairUnit = regexp.MustCompile(`^netbridge-pairing-[0-9]+\.service$`)
var rc34Workspace = regexp.MustCompile(`^netbridge-setup\.[0-9]+$`)

func init()                                     { rc34Uninstall = universalIntegratedRemove }
func rc34System(args ...string) (string, error) { return runCommand("/usr/bin/systemctl", args...) }
func rc34Fields(unit string) (map[string]string, error) {
	s, e := rc34System("show", unit, "-p", "LoadState", "-p", "ActiveState", "-p", "MainPID", "-p", "ControlPID", "-p", "FragmentPath", "-p", "ExecStart")
	m := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(l, "=")
		if ok {
			m[k] = v
		}
	}
	if e != nil && m["LoadState"] != "not-found" {
		return nil, e
	}
	if m["LoadState"] == "" {
		return nil, fmt.Errorf("missing unit state: %s", unit)
	}
	return m, nil
}
func rc34Workers() ([]string, error) {
	s, e := rc34System("list-units", "--all", "--plain", "--no-legend", "--no-pager", "netbridge-pairing-*.service")
	if e != nil {
		return nil, e
	}
	var units []string
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if !rc34PairUnit.MatchString(f[0]) {
			return nil, fmt.Errorf("unexpected pairing unit: %s", f[0])
		}
		units = append(units, f[0])
	}
	return units, nil
}
func rc34SafeTree(path string) error {
	if e := nativeTrustedDirectory(filepath.Dir(path)); e != nil {
		return e
	}
	root, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if root.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("symlink refused: %s", path)
	}
	return filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink refused: %s", p)
		}
		if d.IsDir() {
			return nativeTrustedDirectory(p)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("special file refused: %s", p)
		}
		return managedTrustedFile(p, false)
	})
}
func rc34RemoveNative(out io.Writer, complete bool) error {
	return nativeWithInstallLock(
		nativeLinuxLayout().LockPath,
		func() error {
			return rc34RemoveNativeLocked(out, complete)
		},
	)
}

func rc34RemoveNativeLocked(out io.Writer, complete bool) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root required")
	}
	layout := nativeLinuxLayout()
	return func() error {
		// Refuse to operate on an unrelated or legacy production deployment.
		legacy, e := rc34Fields("netbridge-production.service")
		if e != nil {
			return e
		}
		if legacy["LoadState"] != "not-found" {
			return fmt.Errorf("legacy production service detected; separate migration required")
		}
		paths := []string{layout.ConfigDir, layout.UnitPath, layout.UnitPath + ".d"}
		journalOwned, e := rc3621JournalOwned()
		if e != nil {
			return e
		}
		if journalOwned {
			paths = append(paths, rc3621JournalConfig)
		}
		if complete {
			paths = append(paths, layout.CorePath, "/var/lib/netbridge")
		}
		managers := []string{}
		if complete {
			var err error
			managers, err = rc35ManagerPaths()
			if err != nil {
				return err
			}
		}
		for _, p := range managers {
			if e := rc34SafeTree(p); e != nil {
				return e
			}
		}
		entries, e := os.ReadDir("/var/lib")
		if e != nil {
			return e
		}
		for _, d := range entries {
			if rc34Workspace.MatchString(d.Name()) {
				paths = append(paths, filepath.Join("/var/lib", d.Name()))
			}
		}
		for _, p := range paths {
			if e := rc34SafeTree(p); e != nil {
				return e
			}
		}
		if e := rc36CheckManifest(out, layout); e != nil {
			return e
		}
		main, e := rc34Fields(nativeServiceName)
		if e != nil {
			return e
		}
		if main["LoadState"] != "not-found" && (main["FragmentPath"] != layout.UnitPath || !strings.Contains(main["ExecStart"], "path="+layout.CorePath+" ;")) {
			return fmt.Errorf("unrecognized main service ownership")
		}
		workers, e := rc34Workers()
		if e != nil {
			return e
		}
		for _, u := range workers {
			m, e := rc34Fields(u)
			if e != nil {
				return e
			}
			if !strings.Contains(m["ExecStart"], " pairing-worker /var/lib/netbridge-setup.") {
				return fmt.Errorf("unrecognized pairing worker: %s", u)
			}
		}
		for _, u := range append(workers, nativeServiceName) {
			m, e := rc34Fields(u)
			if e != nil {
				return e
			}
			if m["LoadState"] == "not-found" {
				continue
			}
			if _, e = rc34System("stop", u); e != nil {
				return e
			}
			m, e = rc34Fields(u)
			if e != nil {
				return e
			}
			if m["LoadState"] != "not-found" && ((m["ActiveState"] != "inactive" && m["ActiveState"] != "failed") || m["MainPID"] != "0" || m["ControlPID"] != "0") {
				return fmt.Errorf("shutdown unconfirmed: %s", u)
			}
			fmt.Fprintln(out, "[PASS] Stopped:", u)
		}
		if main["LoadState"] != "not-found" {
			if _, e = rc34System("disable", nativeServiceName); e != nil {
				return e
			}
		}
		if journalOwned {
			if e := rc3621StopJournal(); e != nil {
				return e
			}
		}
		for _, p := range paths {
			if e := rc34SafeTree(p); e != nil {
				return e
			}
			if _, e := os.Lstat(p); os.IsNotExist(e) {
				fmt.Fprintln(out, "[SKIP] Already absent:", p)
				continue
			} else if e != nil {
				return e
			}
			if e := rc36RemoveCounted(out, p); e != nil {
				return e
			}
		}
		_, _ = rc34System("reset-failed", nativeServiceName)
		if _, e = rc34System("daemon-reload"); e != nil {
			return e
		}
		m, e := rc34Fields(nativeServiceName)
		if e != nil {
			return e
		}
		if m["LoadState"] != "not-found" {
			return fmt.Errorf("unit still present")
		}
		w, e := rc34Workers()
		if e != nil {
			return e
		}
		if len(w) != 0 {
			return fmt.Errorf("pairing units remain: %v", w)
		}
		fmt.Fprintln(out, "[PASS] Main unit and pairing units absent")
		s, e := runCommand("ss", "-lntup")
		if e != nil {
			return e
		}
		if strings.Contains(s, `"netbridge-core"`) || strings.Contains(s, `"netbridge"`) {
			return fmt.Errorf("NetBridge listener remains")
		}
		fmt.Fprintln(out, "[PASS] No named NetBridge listeners detected")
		if e := uninstallRuntimeCleanup(out); e != nil {
			return e
		}
		for _, p := range managers {
			if e := finalUninstallRemoveOne(p); e != nil {
				return e
			}
			if _, e := os.Lstat(p); !os.IsNotExist(e) {
				return fmt.Errorf("manager removal unconfirmed: %s", p)
			}
			fmt.Fprintln(out, "[PASS] Absent:", p)
			fmt.Fprintln(out, "[COUNT] Files=1 Directories=0")
			// Preserve the parent directory and sibling files.
		}
		return nil
	}()
}

// Discover the running manager independently of its release directory name.
func rc35ManagerPaths() ([]string, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	if !filepath.IsAbs(exe) || filepath.Clean(exe) != exe || !uninstallManagerName(filepath.Base(exe)) {
		return nil, fmt.Errorf("unsupported manager path: %s", exe)
	}
	if filepath.Dir(exe) != "/usr/local/bin" && filepath.Dir(filepath.Dir(exe)) != "/root" {
		return nil, fmt.Errorf("manager must be in a dedicated directory under /root or /usr/local/bin: %s", exe)
	}
	if e := rc34SafeTree(exe); e != nil {
		return nil, e
	}
	actual, e := os.Stat("/proc/self/exe")
	if e != nil {
		return nil, e
	}
	candidate, e := os.Lstat(exe)
	if e != nil {
		return nil, e
	}
	if !candidate.Mode().IsRegular() || !os.SameFile(actual, candidate) {
		return nil, fmt.Errorf("running manager identity mismatch")
	}
	allowed := map[string]string{"/root/netbridge-rc32/netbridge": "0deeb17c11d807579e18cc217c808f0ad2683da890b2cac682d9d567947093d7", "/root/netbridge-rc34/netbridge": "4e3f20bd357baee2db0dde2c5ae83fb621bc7119d3c12d7ef5b1348afb8a6078", "/root/netbridge-rc34-fix2/netbridge": "6cf19c5f6d36147bedcd2fd11622e8510195856ea9e8a8138306d4bc1a8d113b", "/root/netbridge-rc34-fix3/netbridge": "", "/usr/local/bin/netbridge": ""}
	allowed["/root/netbridge-rc35-ui/netbridge"] = "08e2eec37a01bd3c27980b81dd9ddbc91401be3a41e41e41068d87975d52a8af"
	allowed["/root/netbridge-rc34-fix3/netbridge"] = "3f28a289f3cd846146d08d98808111a94933d4566987e1d061f12d8ae8eda4ad"
	allowed[exe] = ""
	candidates := []string{exe}
	for _, p := range []string{"/root/netbridge-rc32/netbridge", "/root/netbridge-rc34/netbridge", "/root/netbridge-rc34-fix2/netbridge", "/root/netbridge-rc34-fix3/netbridge", "/root/netbridge-rc35-ui/netbridge", "/usr/local/bin/netbridge"} {
		if p != exe {
			candidates = append(candidates, p)
		}
	}
	var paths []string
	for _, p := range candidates {
		if _, e := os.Lstat(p); os.IsNotExist(e) {
			continue
		} else if e != nil {
			return nil, e
		}
		if e := rc34SafeTree(p); e != nil {
			return nil, e
		}
		if p != exe {
			b, e := os.ReadFile(p)
			if e != nil {
				return nil, e
			}
			h := sha256.Sum256(b)
			if allowed[p] == "" || hex.EncodeToString(h[:]) != allowed[p] {
				return nil, fmt.Errorf("unverified manager retained: %s", p)
			}
		}
		// Verified manager ownership does not include siblings.
		paths = append(paths, p)
	}
	return paths, nil
}

// Fixed native ownership schema. Never execute or remove arbitrary manifest paths.
const rc36ManifestName = "resource-manifest.json"
const rc36Manifest = `{"schema":1,"owner":"netbridge-native","config":"/etc/netbridge","core":"/usr/local/bin/netbridge-core","unit":"/etc/systemd/system/netbridge.service","dependencies":[],"firewall_rules":[]}`

func rc36CheckManifest(out io.Writer, l nativeInstallLayout) error {
	p := filepath.Join(l.ConfigDir, rc36ManifestName)
	b, e := os.ReadFile(p)
	if os.IsNotExist(e) {
		fmt.Fprintln(out, "[INFO] Legacy or absent installation: fixed native ownership checks")
		return nil
	}
	if e != nil {
		return e
	}
	if string(b) != rc36Manifest {
		return fmt.Errorf("unrecognized resource manifest")
	}
	fmt.Fprintln(out, "[PASS] Native resource manifest verified")
	return nil
}
func rc36RemoveCounted(out io.Writer, p string) error {
	f, d := 0, 0
	if e := filepath.WalkDir(p, func(_ string, entry os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if entry.IsDir() {
			d++
		} else {
			f++
		}
		return nil
	}); e != nil {
		return e
	}
	if e := finalUninstallRemoveTree(p); e != nil {
		return e
	}
	if _, e := os.Lstat(p); !os.IsNotExist(e) {
		return fmt.Errorf("removal unconfirmed: %s", p)
	}
	fmt.Fprintln(out, "[PASS] Absent:", p)
	fmt.Fprintf(out, "[COUNT] Files=%d Directories=%d\n", f, d)
	return nil
}
