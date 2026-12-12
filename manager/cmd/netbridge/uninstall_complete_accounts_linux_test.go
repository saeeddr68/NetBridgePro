//go:build linux

package main

import (
	"syscall"
	"testing"
)

func TestCompleteLegacyAccountProfile(t *testing.T) {
	for _, a := range [][]string{{"netbridge", "x", "997", "987", "", "/nonexistent", "/usr/sbin/nologin"}, {"netbridge-mux", "x", "995", "986", "", "/home/netbridge-mux", "/usr/sbin/nologin"}} {
		if !completeLegacyAccount(a[0], a) {
			t.Fatal(a)
		}
		a[6] = "/bin/bash"
		if completeLegacyAccount(a[0], a) {
			t.Fatal("interactive account accepted")
		}
	}
}
func TestCompleteJournalNamespace(t *testing.T) {
	if !completeJournalUnit("systemd-journald@netbridge.service") || !completeJournalUnit("systemd-journald@netbridge.socket") || completeJournalUnit("systemd-journald.service") || completeJournalUnit("systemd-journald@other.service") {
		t.Fatal("namespace mismatch")
	}
}

func TestCompletePersistentJournalAncestorMode(t *testing.T) {
	for i := 0; i < 4; i++ {
		if !completeJournalAncestorMode(i, 0, syscall.S_IFDIR|0755) {
			t.Fatal(i)
		}
		if completeJournalAncestorMode(i, 1, syscall.S_IFDIR|0755) || completeJournalAncestorMode(i, 0, syscall.S_IFLNK|0755) || completeJournalAncestorMode(i, 0, syscall.S_IFDIR|0777) {
			t.Fatal(i)
		}
		if completeJournalAncestorMode(i, 0, syscall.S_IFDIR|0775) != (i == 2) {
			t.Fatal(i)
		}
	}
	for _, p := range []string{"/var/log", "/var/log/journal", "/var/log/journal/other.netbridge", "/var/log/journal/../journal"} {
		if completeJournalPath(p) {
			t.Fatal(p)
		}
	}
}
