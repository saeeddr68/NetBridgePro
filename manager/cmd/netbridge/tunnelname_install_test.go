package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestTunnelNameInstallTransaction(t *testing.T) {
	for _, role := range []string{"iran", "foreign"} {
		for _, fail := range []bool{false, true} {
			root := t.TempDir()
			layout := nativeFlowLayout(root)
			request := nativeFlowFixture(t, role)
			request.TunnelName = "Test Node"

			err := installNativeFiles(
				request,
				layout,
				func(string, string) error {
					return nil
				},
				func(*nativeTransaction) error {
					if fail {
						return fmt.Errorf("injected failure")
					}
					return nil
				},
			)

			path := filepath.Join(
				layout.ConfigDir, tunnelNameFile,
			)

			if fail {
				if err == nil {
					t.Fatal("failure not propagated")
				}
				if _, e := os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("rollback retained tunnel name")
				}
				continue
			}

			if err != nil {
				t.Fatal(err)
			}

			data, err := os.ReadFile(path)
			if err != nil || string(data) != request.TunnelName {
				t.Fatal("installed tunnel name mismatch")
			}
		}
	}
}

func TestInvalidTunnelNameInstallRejected(t *testing.T) {
	root := t.TempDir()
	layout := nativeFlowLayout(root)
	request := nativeFlowFixture(t, "iran")
	request.TunnelName = "../invalid"

	err := installNativeFiles(
		request,
		layout,
		func(string, string) error {
			t.Fatal("invalid name reached verification")
			return nil
		},
		func(*nativeTransaction) error {
			t.Fatal("invalid name reached activation")
			return nil
		},
	)

	if err == nil {
		t.Fatal("invalid tunnel name accepted")
	}

	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("invalid name created installation artifacts")
	}
}
