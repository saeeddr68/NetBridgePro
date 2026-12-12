package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var maintenanceBackup = func(string) (string, error) { return "", fmt.Errorf("Linux backup backend unavailable") }

func maintenanceMenu(s *bufio.Scanner, out io.Writer) {
	for {
		fmt.Fprintln(out, "\n========== BACKUP & RESTORE ==========\n01. Create private configuration backup\n02. Verify backup integrity\n00. Back")
		fmt.Fprint(out, "Select an option: ")
		if !s.Scan() {
			return
		}
		switch releaseMenuChoice(s.Text()) {
		case "00":
			return
		case "01":
			p, ok := operationalInput(s, out, "Existing private backup parent: ")
			if !ok {
				return
			}
			v, e := maintenanceBackup(p)
			if e != nil {
				fmt.Fprintln(out, "Backup failed:", e)
			} else {
				fmt.Fprintln(out, "Backup completed successfully:", v)
			}
		case "02":
			p, ok := operationalInput(s, out, "Private backup directory: ")
			if !ok {
				return
			}
			if e := verifyConfigBackup(p); e != nil {
				fmt.Fprintln(out, "Verification failed:", e)
			} else {
				fmt.Fprintln(out, "Backup verified successfully. No live files changed.")
			}
		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}
func uninstallNotice(out io.Writer) {
	fmt.Fprintln(out, "Uninstall unavailable: safe service removal and recovery are not implemented yet. No files changed.")
}
func createConfigBackup(source, parent string) (string, error) {
	if e := checkPrivateDir(source); e != nil {
		return "", e
	}
	if e := checkPrivateDir(parent); e != nil {
		return "", e
	}
	dir := filepath.Join(parent, "netbridge-"+time.Now().UTC().Format("20060102-150405.000000000"))
	if e := os.Mkdir(dir, 0700); e != nil {
		return "", e
	}
	success := false
	defer func() {
		if !success {
			for _, n := range roleFiles {
				os.Remove(filepath.Join(dir, n))
			}
			os.Remove(filepath.Join(dir, "manifest.json"))
			os.Remove(dir)
		}
	}()
	hashes := map[string]string{}
	for _, n := range roleFiles {
		b, e := readPrivateFile(filepath.Join(source, n), managedMaxConfigSize)
		if e != nil {
			return "", e
		}
		hashes[n] = fmt.Sprintf("%x", sha256.Sum256(b))
		e = writePrivateFile(filepath.Join(dir, n), b)
		clear(b)
		if e != nil {
			return "", e
		}
	}
	b, e := json.Marshal(hashes)
	if e != nil {
		return "", e
	}
	if e = writePrivateFile(filepath.Join(dir, "manifest.json"), b); e != nil {
		return "", e
	}
	if e = verifyConfigBackup(dir); e != nil {
		return "", e
	}
	success = true
	return dir, nil
}
func verifyConfigBackup(dir string) error {
	if e := checkPrivateDir(dir); e != nil {
		return e
	}
	b, e := readPrivateFile(filepath.Join(dir, "manifest.json"), 16384)
	if e != nil {
		return e
	}
	var hashes map[string]string
	if e = json.Unmarshal(b, &hashes); e != nil {
		return e
	}
	if len(hashes) != len(roleFiles) {
		return fmt.Errorf("invalid manifest")
	}
	for _, n := range roleFiles {
		b, e := readPrivateFile(filepath.Join(dir, n), managedMaxConfigSize)
		if e != nil {
			return e
		}
		h := fmt.Sprintf("%x", sha256.Sum256(b))
		clear(b)
		if h != hashes[n] {
			return fmt.Errorf("hash mismatch: %s", n)
		}
	}
	return nil
}
