//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func uninstallRuntimeOwned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 &&
		info.Mode().Perm()&0022 == 0 &&
		info.Mode()&os.ModeSymlink == 0
}

func uninstallRuntimeDir(
	out io.Writer,
	dir string,
	socketName string,
	lockAllowed bool,
) error {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}

	if !info.IsDir() || !uninstallRuntimeOwned(info) ||
		info.Mode().Perm() != 0700 {
		fmt.Fprintln(out, "[RETAINED] Unverified runtime:", dir)
		return nil
	}

	if err := nativeTrustedDirectory(filepath.Dir(dir)); err != nil {
		return err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}

	// Reject unexpected objects before removing anything.
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)

		item, err := os.Lstat(path)
		if err != nil {
			return err
		}

		if !uninstallRuntimeOwned(item) {
			fmt.Fprintln(out, "[RETAINED] Unverified object:", path)
			return nil
		}

		switch {
		case name == socketName:
			if item.Mode()&os.ModeSocket == 0 {
				fmt.Fprintln(out, "[RETAINED] Unexpected socket type:", path)
				return nil
			}

		case (name == ".control.lock" || name == socketName+".lock") && lockAllowed:
			if !item.Mode().IsRegular() ||
				item.Mode().Perm() != 0600 ||
				item.Sys().(*syscall.Stat_t).Nlink != 1 {
				fmt.Fprintln(out, "[RETAINED] Unsafe lock:", path)
				return nil
			}

		default:
			fmt.Fprintln(out, "[RETAINED] Unknown runtime entry:", path)
			return nil
		}
	}

	// Keep existing process-lock files. Never unlink
	// an inode that another process might still lock.
	keepDirectory := false
	for _, entry := range entries {
		if entry.Name() == ".control.lock" ||
			entry.Name() == socketName+".lock" {
			keepDirectory = true
			fmt.Fprintln(out, "[RETAINED] Stable lock:",
				filepath.Join(dir, entry.Name()))
		}
	}

	socket := filepath.Join(dir, socketName)

	if item, err := os.Lstat(socket); err == nil {
		conn, dialErr := net.DialTimeout(
			"unix", socket, time.Second,
		)

		if dialErr == nil {
			conn.Close()
			fmt.Fprintln(out, "[RETAINED] Active socket:", socket)
			return nil
		}

		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return fmt.Errorf("socket state uncertain: %w", dialErr)
		}

		fresh, err := os.Lstat(socket)
		if err != nil {
			return err
		}

		if !os.SameFile(item, fresh) ||
			!uninstallRuntimeOwned(fresh) ||
			fresh.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("runtime socket identity changed")
		}

		if err := os.Remove(socket); err != nil {
			return err
		}

		fmt.Fprintln(out, "[PASS] Stale socket removed:", socket)

	} else if !os.IsNotExist(err) {
		return err
	}

	if keepDirectory {
		fmt.Fprintln(out, "[PASS] Runtime checked; stable lock preserved:", dir)
		return nil
	}

	fresh, err := os.Lstat(dir)
	if err != nil {
		return err
	}

	if !os.SameFile(info, fresh) {
		return fmt.Errorf("runtime directory identity changed")
	}

	// Nonrecursive removal: unknown files cannot be deleted.
	if err := os.Remove(dir); err != nil {
		return err
	}

	fmt.Fprintln(out, "[PASS] Empty runtime removed:", dir)
	return nil
}

func uninstallRuntimeCleanup(out io.Writer) error {
	if finalActiveSnapshot == nil {
		return fmt.Errorf("runtime cleanup requires approved uninstall")
	}
	for _, unit := range []string{
		nativeServiceName,
		rc364ControlUnit,
	} {
		state, err := rc34Fields(unit)
		if err != nil {
			return err
		}

		if state["LoadState"] != "not-found" {
			return fmt.Errorf("runtime cleanup blocked: %s", unit)
		}
	}

	if err := uninstallRuntimeDir(
		out, "/run/netbridge-control",
		"control.sock", true,
	); err != nil {
		return err
	}

	return uninstallRuntimeDir(
		out, "/run/netbridge-telemetry",
		"core.sock", true,
	)
}
