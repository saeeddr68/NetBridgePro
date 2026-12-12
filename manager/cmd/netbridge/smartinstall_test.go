package main

import "testing"

func TestSmartInstallConfirmation(t *testing.T) {
	for _, s := range []string{"y", "Y", "yes", "INSTALL"} {
		if !quickAccepted(s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"", "n", "no", "maybe"} {
		if quickAccepted(s) {
			t.Fatal(s)
		}
	}
}
func TestSmartInstallKnownCore(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		if !validOfflineDigest(rc2CoreDigest(arch)) {
			t.Fatal(arch)
		}
	}
	if rc2CoreDigest("unknown") != "" {
		t.Fatal("unknown architecture trusted")
	}
}
