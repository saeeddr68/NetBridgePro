package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardResource(t *testing.T) {
	var b bytes.Buffer
	resourceRow(&b, "RAM", "", 20, 100)
	if !strings.Contains(b.String(), "[####----------------]  20.0%") {
		t.Fatal(b.String())
	}
	a, i, ok := cpuCounters("cpu 10 0 5 80 5 0 0 0 0 0")
	if !ok || a != 100 || i != 85 {
		t.Fatal(a, i, ok)
	}
}
func TestMaintenanceBackupIntegrity(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "source")
	dst := filepath.Join(root, "dest")
	for _, p := range []string{src, dst} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, n := range roleFiles {
		if e := os.WriteFile(filepath.Join(src, n), []byte(n), 0600); e != nil {
			t.Fatal(e)
		}
	}
	p, e := createConfigBackup(src, dst)
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyConfigBackup(p); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(p, "config.json"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if verifyConfigBackup(p) == nil {
		t.Fatal("tampering accepted")
	}
}
