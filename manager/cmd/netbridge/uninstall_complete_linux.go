//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type completeRemovalPlan struct {
	Paths    []string
	Units    []string
	Identity map[string]os.FileInfo
}

var completeApproved *completeRemovalPlan

func completeName(name string) bool {
	name = strings.ToLower(name)

	return name == "netbridge" ||
		strings.HasPrefix(name, "netbridge-") ||
		strings.HasPrefix(name, "netbridge_") ||
		strings.HasPrefix(name, "netbridge.") ||
		strings.HasPrefix(name, "netbridgepro") ||
		strings.HasPrefix(name, "nbp-") ||
		strings.HasPrefix(name, "nbp_") ||
		strings.HasPrefix(name, "pre-netbridge") ||
		strings.HasPrefix(name, "journald@netbridge")
}

func completeScan() (*completeRemovalPlan, error) {
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("root required")
	}

	p := &completeRemovalPlan{
		Identity: make(map[string]os.FileInfo),
	}

	roots := []string{
		"/root",
		"/etc",
		"/opt",
		"/usr/local",
		"/usr/bin",
		"/usr/sbin",
		"/var/lib",
		"/var/log",
		"/var/cache",
		"/var/backups",
		"/run",
		"/tmp",
		"/var/tmp",
		"/home",
		"/usr/lib/systemd/system",
	}

	for _, root := range roots {
		info, err := os.Lstat(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}

		if !info.IsDir() {
			continue
		}

		base, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil, fmt.Errorf("stat unavailable: %s", root)
		}

		err = filepath.WalkDir(root, func(
			path string,
			entry os.DirEntry,
			err error,
		) error {
			if err != nil {
				return err
			}

			if path == root {
				return nil
			}

			info, err := entry.Info()
			if err != nil {
				return err
			}

			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return fmt.Errorf("stat unavailable: %s", path)
			}

			if stat.Dev != base.Dev {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}

			if !completeName(entry.Name()) && !completeJournalPath(path) {
				return nil
			}

			if stat.Uid != 0 {
				name := entry.Name()
				a, e := completeLocalEntry("/etc/passwd", name)
				if e != nil {
					return e
				}
				if a == nil || !completeLegacyAccount(name, a) || a[5] != path || a[2] != strconv.FormatUint(uint64(stat.Uid), 10) {
					return nil
				}
			}

			p.Paths = append(p.Paths, path)
			p.Identity[path] = info

			if entry.IsDir() {
				return filepath.SkipDir
			}

			return nil
		})

		if err != nil {
			return nil, err
		}
	}

	for _, args := range [][]string{
		{"list-unit-files", "--no-legend", "--no-pager"},
		{"list-units", "--all", "--plain", "--no-legend", "--no-pager"},
	} {
		output, err := rc34System(args...)
		if err != nil {
			return nil, err
		}

		for _, line := range strings.Split(output, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}

			unit := fields[0]

			if (completeName(unit) || completeJournalUnit(unit)) &&
				!strings.ContainsAny(unit, "/ \t") {
				p.Units = append(p.Units, unit)
			}
		}
	}

	p.Paths = reviewUnique(p.Paths)
	p.Units = reviewUnique(p.Units)
	sort.SliceStable(p.Units, func(i, j int) bool {
		return !completeJournalUnit(p.Units[i]) && completeJournalUnit(p.Units[j]) || completeJournalUnit(p.Units[i]) && completeJournalUnit(p.Units[j]) && strings.HasSuffix(p.Units[i], ".socket") && !strings.HasSuffix(p.Units[j], ".socket")
	})

	return p, nil
}

func completePreview(out io.Writer) error {
	completeApproved = nil

	p, err := completeScan()
	if err != nil {
		return err
	}

	fmt.Fprintln(out, "\n=== COMPLETE UNINSTALL ===")

	for _, unit := range p.Units {
		fmt.Fprintln(out, "[STOP]", unit)
	}

	for _, path := range p.Paths {
		fmt.Fprintln(out, "[REMOVE]", path)
	}

	for _, name := range []string{"netbridge", "netbridge-mux"} {
		if a, _ := completeLocalEntry("/etc/passwd", name); a != nil {
			fmt.Fprintln(out, "[REMOVE ACCOUNT]", name)
		}
		if g, _ := completeLocalEntry("/etc/group", name); g != nil {
			fmt.Fprintln(out, "[REMOVE GROUP]", name)
		}
	}
	fmt.Fprintf(out, "Services: %d\n", len(p.Units))
	fmt.Fprintf(out, "Removal paths: %d\n", len(p.Paths))

	fmt.Fprintln(out, "WARNING: NetBridge backups are included.")
	fmt.Fprintln(out, "WARNING: Active tunnels will disconnect.")
	fmt.Fprintln(out, "Close all other NetBridge sessions.")
	fmt.Fprintln(out, "Xray, X-UI, Nginx and SSH are excluded.")

	completeApproved = p
	return nil
}

func completeRemoveTree(out io.Writer, path string, expected os.FileInfo) error {
	files, dirs := 0, 0
	var locks []*os.File
	defer func() {
		for _, f := range locks {
			f.Close()
		}
	}()
	info, err := os.Lstat(path)

	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}

	if !os.SameFile(info, expected) {
		return fmt.Errorf("path changed: %s", path)
	}

	if completeJournalPath(path) && strings.HasPrefix(path, "/var/log/journal/") {
		// Pin the parent directory before operating on the approved leaf.
		parent, e := completeOpenPersistentJournalParent()
		if e != nil {
			return e
		}
		defer parent.Close()
		path = fmt.Sprintf("/proc/self/fd/%d/%s", parent.Fd(), filepath.Base(path))
		fresh, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !fresh.IsDir() || !os.SameFile(fresh, expected) {
			return fmt.Errorf("journal identity changed")
		}
	} else if err := nativeTrustedDirectory(filepath.Dir(path)); err != nil {
		return err
	}

	base := info.Sys().(*syscall.Stat_t)

	err = filepath.WalkDir(path, func(
		name string,
		entry os.DirEntry,
		err error,
	) error {
		if err != nil {
			return err
		}

		item, err := entry.Info()
		if err != nil {
			return err
		}

		stat := item.Sys().(*syscall.Stat_t)

		if stat.Dev != base.Dev {
			return fmt.Errorf("nested filesystem: %s", name)
		}

		if item.Mode()&os.ModeSocket != 0 {
			conn, e := net.DialTimeout("unix", name, time.Second)
			if e == nil {
				conn.Close()
				return fmt.Errorf("active socket: %s", name)
			}
			if !errors.Is(e, syscall.ECONNREFUSED) {
				return fmt.Errorf("socket state uncertain: %s: %w", name, e)
			}
		}

		if item.IsDir() {
			dirs++
		} else {
			files++
		}
		if strings.HasSuffix(entry.Name(), ".lock") && item.Mode().IsRegular() {
			fd, e := syscall.Open(name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
			if e != nil {
				return e
			}
			f := os.NewFile(uintptr(fd), name)
			locks = append(locks, f)
			fresh, e := f.Stat()
			if e != nil {
				return e
			}
			if !os.SameFile(item, fresh) {
				return fmt.Errorf("lock changed: %s", name)
			}
			if e = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
				return fmt.Errorf("lock busy: %s: %w", name, e)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err = os.RemoveAll(path); err != nil {
		return err
	}
	fmt.Fprintf(out, "[COUNT] Files=%d Directories=%d\n", files, dirs)
	return nil
}

func completeExecute(out io.Writer) error {
	p := completeApproved
	completeApproved = nil

	if p == nil {
		return fmt.Errorf("approved inventory required")
	}

	before, err := universalProtectedState()
	if err != nil {
		return err
	}

	current, err := completeScan()
	if err != nil {
		return err
	}

	if strings.Join(p.Paths, "\n") != strings.Join(current.Paths, "\n") ||
		strings.Join(p.Units, "\n") != strings.Join(current.Units, "\n") {
		return fmt.Errorf("inventory changed; retry uninstall")
	}

	for _, path := range p.Paths {
		if !os.SameFile(p.Identity[path], current.Identity[path]) {
			return fmt.Errorf("path changed: %s", path)
		}
	}

	for _, unit := range p.Units {
		state, err := rc34Fields(unit)
		if err != nil {
			return err
		}
		if state["LoadState"] == "not-found" {
			fmt.Fprintln(out, "[SKIP] Absent unit:", unit)
			continue
		}
		_, stopErr := rc34System("stop", unit)
		state, err = rc34Fields(unit)
		if err != nil {
			return err
		}
		if state["LoadState"] == "not-found" {
			fmt.Fprintln(out, "[SKIP] Absent unit:", unit)
			continue
		}
		if (state["MainPID"] != "" && state["MainPID"] != "0") || (state["ControlPID"] != "" && state["ControlPID"] != "0") || (state["ActiveState"] != "inactive" && state["ActiveState"] != "failed") {
			return fmt.Errorf("service still active: %s (%v)", unit, stopErr)
		}
		if !completeJournalUnit(unit) {
			_, _ = rc34System("disable", unit)
		}
		fmt.Fprintln(out, "[PASS] Stopped:", unit)
	}
	// Runtime directories and unit symlinks may disappear during stop/disable.
	p, err = completeScan()
	if err != nil {
		return err
	}
	var failures []error
	for _, name := range []string{"netbridge", "netbridge-mux"} {
		if e := completeRemoveAccount(out, name); e != nil {
			failures = append(failures, e)
			fmt.Fprintln(out, "[FAIL]", e)
		}
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}

	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return err
	}

	// Remove the running Manager's directory or binary last.
	sort.SliceStable(p.Paths, func(i, j int) bool {
		a := p.Paths[i]
		b := p.Paths[j]

		lastA := executable == a ||
			strings.HasPrefix(executable, a+"/")

		lastB := executable == b ||
			strings.HasPrefix(executable, b+"/")

		return !lastA && lastB
	})

	for _, path := range p.Paths {
		if _, e := os.Lstat(path); os.IsNotExist(e) {
			fmt.Fprintln(out, "[SKIP] Absent path:", path)
			continue
		}
		if err := completeRemoveTree(out, path, p.Identity[path]); err != nil {
			failures = append(failures, err)
			fmt.Fprintln(out, "[FAIL]", err)
			continue
		}

		fmt.Fprintln(out, "[PASS] Removed:", path)
	}

	if _, err := rc34System("daemon-reload"); err != nil {
		return err
	}

	after, err := universalProtectedState()
	if err != nil {
		return err
	}

	if before != after {
		return fmt.Errorf("protected service state changed")
	}

	remaining, err := completeScan()
	if err != nil {
		return err
	}

	incomplete := len(failures) != 0
	for _, name := range []string{"netbridge", "netbridge-mux"} {
		if a, e := completeLocalEntry("/etc/passwd", name); e != nil || a != nil {
			fmt.Fprintln(out, "[REMAINING ACCOUNT]", name)
			incomplete = true
		}
		if g, e := completeLocalEntry("/etc/group", name); e != nil || g != nil {
			fmt.Fprintln(out, "[REMAINING GROUP]", name)
			incomplete = true
		}
	}

	for _, path := range remaining.Paths {
		fmt.Fprintln(out, "[REMAINING]", path)
		incomplete = true
	}

	for _, unit := range remaining.Units {
		state, err := rc34Fields(unit)
		if err != nil {
			return err
		}

		if state["LoadState"] != "not-found" && (!completeJournalUnit(unit) || (state["ActiveState"] != "inactive" && state["ActiveState"] != "failed")) {
			fmt.Fprintln(out, "[REMAINING]", unit)
			incomplete = true
		}
	}

	fmt.Fprintln(out, "[PASS] Protected services unchanged")

	if incomplete {
		return fmt.Errorf("cleanup completed with retained resources")
	}

	return nil
}

func completeJournalUnit(unit string) bool {
	switch unit {
	case "systemd-journald@netbridge.service", "systemd-journald@netbridge.socket", "systemd-journald-varlink@netbridge.socket", "systemd-journald-audit@netbridge.socket":
		return true
	}
	return false
}

func completeLocalEntry(path, name string) ([]string, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if f[0] == name {
			return f, nil
		}
	}
	return nil, nil
}

func completeLegacyAccount(name string, a []string) bool {
	if len(a) != 7 || a[0] != name || (name != "netbridge" && name != "netbridge-mux") {
		return false
	}
	uid, e := strconv.Atoi(a[2])
	if e != nil || uid < 100 || uid >= 1000 {
		return false
	}
	return (a[6] == "/usr/sbin/nologin" || a[6] == "/sbin/nologin" || a[6] == "/bin/false") && (a[5] == "/nonexistent" || a[5] == "/home/"+name || a[5] == "/var/lib/"+name)
}

func completeRemoveAccount(out io.Writer, name string) error {
	a, e := completeLocalEntry("/etc/passwd", name)
	if e != nil {
		return e
	}
	g, e := completeLocalEntry("/etc/group", name)
	if e != nil {
		return e
	}
	if a != nil {
		if !completeLegacyAccount(name, a) {
			return fmt.Errorf("unverified service account: %s", name)
		}
		if g != nil && (len(g) != 4 || g[2] != a[3] || (g[3] != "" && g[3] != name)) {
			return fmt.Errorf("shared or mismatched group: %s", name)
		}
		// userdel without force or recursive home deletion refuses running accounts.
		if msg, e := runCommand("/usr/sbin/userdel", name); e != nil {
			return fmt.Errorf("userdel %s: %v %s", name, e, msg)
		}
		fmt.Fprintln(out, "[PASS] Removed account:", name)
	}
	g, e = completeLocalEntry("/etc/group", name)
	if e != nil {
		return e
	}
	if g == nil {
		return nil
	}
	if len(g) != 4 || g[3] != "" {
		return fmt.Errorf("shared group: %s", name)
	}
	gid, e := strconv.Atoi(g[2])
	if e != nil || gid < 100 || gid >= 1000 {
		return fmt.Errorf("unverified group: %s", name)
	}
	b, e := os.ReadFile("/etc/passwd")
	if e != nil {
		return e
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) == 7 && f[3] == g[2] {
			return fmt.Errorf("group still used: %s", name)
		}
	}
	if msg, e := runCommand("/usr/sbin/groupdel", name); e != nil {
		return fmt.Errorf("groupdel %s: %v %s", name, e, msg)
	}
	fmt.Fprintln(out, "[PASS] Removed group:", name)
	return nil
}

func completeJournalPath(path string) bool {
	if path == "/run/systemd/journal.netbridge" {
		return true
	}
	if !strings.HasSuffix(path, ".netbridge") {
		return false
	}
	b, e := os.ReadFile("/etc/machine-id")
	if e != nil {
		return false
	}
	id := strings.TrimSpace(string(b))
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return path == "/var/log/journal/"+id+".netbridge" || path == "/run/log/journal/"+id+".netbridge" || path == "/run/systemd/journal.netbridge"
}

// Only the persistent journal branch permits group-writable /var/log.
// Every component is opened without following symlinks and pinned by fd.
func completeOpenPersistentJournalParent() (*os.File, error) {
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for i, name := range []string{"", "var", "log", "journal"} {
		if i != 0 {
			next, e := syscall.Openat(fd, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
			syscall.Close(fd)
			if e != nil {
				return nil, e
			}
			fd = next
		}
		var st syscall.Stat_t
		if e := syscall.Fstat(fd, &st); e != nil {
			syscall.Close(fd)
			return nil, e
		}
		if !completeJournalAncestorMode(i, st.Uid, st.Mode) {
			syscall.Close(fd)
			return nil, fmt.Errorf("unsafe journal ancestor: %s", name)
		}
	}
	return os.NewFile(uintptr(fd), "persistent-journal-parent"), nil
}
func completeJournalAncestorMode(index int, uid, mode uint32) bool {
	if uid != 0 || mode&syscall.S_IFMT != syscall.S_IFDIR {
		return false
	}
	if index == 2 {
		return mode&0002 == 0
	}
	return mode&0022 == 0
}
