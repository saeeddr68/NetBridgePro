package main

import (
	"fmt"
	"os"
	"testing"
)

func TestReuseExistingCore(t *testing.T) {
	old := reusableCoreGuard
	defer func() { reusableCoreGuard = old }()
	reusableCoreGuard = func(string) error { return nil }
	for _, mode := range []string{"success", "rollback", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			l := nativeFlowLayout(t.TempDir())
			r := nativeFlowFixture(t, "foreign")
			data := r.Core
			if mode == "mismatch" {
				data = []byte("different")
			}
			if err := os.WriteFile(l.CorePath, data, 0755); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Stat(l.CorePath)
			err := installNativeFiles(r, l, func(string, string) error { return nil }, func(*nativeTransaction) error {
				if mode == "rollback" {
					return fmt.Errorf("activation failed")
				}
				return nil
			})
			if (err == nil) != (mode == "success") {
				t.Fatalf("unexpected result: %v", err)
			}
			after, e := os.Stat(l.CorePath)
			if e != nil || !os.SameFile(before, after) {
				t.Fatal("existing core replaced or removed")
			}
			got, e := os.ReadFile(l.CorePath)
			if e != nil || string(got) != string(data) {
				t.Fatal("existing core modified")
			}
			if mode != "success" {
				if _, e := os.Stat(l.ConfigDir); !os.IsNotExist(e) {
					t.Fatal("config retained")
				}
			}
		})
	}
}
