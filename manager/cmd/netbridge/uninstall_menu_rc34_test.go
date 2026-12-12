package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestRC35Routes(t *testing.T) {
	for _, v := range []struct{ n, l string }{{"09", "Advanced Settings"}, {"10", "Uninstall"}} {
		e, ok := releaseMenuLookup(v.n)
		if !ok || e.Legacy != v.l {
			t.Fatal(v)
		}
	}
	if _, ok := releaseMenuLookup("11"); ok {
		t.Fatal("obsolete route")
	}
	var b bytes.Buffer
	printReleaseMenu(&b)
	if strings.Contains(b.String(), "Backup & Restore") {
		t.Fatal("backup visible")
	}
}
func TestRC35Confirmation(t *testing.T) {
	old := rc34Uninstall
	defer func() { rc34Uninstall = old; rc35Exit = false }()
	calls := 0
	mode := false
	rc34Uninstall = func(_ io.Writer, c bool) error { calls++; mode = c; return nil }
	for _, v := range []string{"01\nn\n", "02\nno\n", "01\n\n", "02\n"} {
		rc34UninstallMenu(bufio.NewScanner(strings.NewReader(v)), io.Discard)
	}
	if calls != 0 {
		t.Fatal("unconfirmed removal")
	}
	rc34UninstallMenu(bufio.NewScanner(strings.NewReader("01\nwrong\nyes\nn\n")), io.Discard)
	if calls != 1 || mode || rc35Exit {
		t.Fatal("tunnel mode")
	}
	rc34UninstallMenu(bufio.NewScanner(strings.NewReader("02\ny\nn\n")), io.Discard)
	if calls != 2 || !mode || !rc35Exit {
		t.Fatal("complete mode")
	}
}

func TestRC36Report(t *testing.T) {
	old := rc34Uninstall
	defer func() { rc34Uninstall = old; rc35Exit = false }()
	rc34Uninstall = func(w io.Writer, _ bool) error {
		io.WriteString(w, "[COUNT] Files=3 Directories=2\n[PASS] Stopped: test.service\n")
		return nil
	}
	var b bytes.Buffer
	rc34UninstallMenu(bufio.NewScanner(strings.NewReader("01\ny\nn\n")), &b)
	for _, v := range []string{"TUNNEL UNINSTALL REPORT", "Files removed       : 3", "Directories removed : 2", "Units stopped       : 1"} {
		if !strings.Contains(b.String(), v) {
			t.Fatal(b.String())
		}
	}
}
