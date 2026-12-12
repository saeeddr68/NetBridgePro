package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func nativeStageFixture(
	t *testing.T,
	role string,
) nativeStageRequest {
	t.Helper()

	root := t.TempDir()

	source := filepath.Join(root, "source")
	packages := filepath.Join(root, "packages")
	keys := filepath.Join(root, "keys")

	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}

	runtime, err := runtimeRole(role)
	if err != nil {
		t.Fatal(err)
	}

	config := fmt.Sprintf(
		`{"role":%q,"mode":"mux",`+
			`"transport":"tcp-tls","tls":{`+
			`"ca_file":"ca.crt",`+
			`"cert_file":"node.crt",`+
			`"key_file":"node.key"}}`,
		runtime,
	)

	files := map[string][]byte{
		"config.json": []byte(config),
		"ca.crt":      []byte("fixture-ca"),
		"node.crt":    []byte("fixture-cert"),
		"node.key":    []byte("fixture-key"),
	}

	for name, data := range files {
		if err := writePrivateFile(
			filepath.Join(source, name),
			data,
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := exportRoleBundle(
		source,
		role,
		packages,
		keys,
	); err != nil {
		t.Fatal(err)
	}

	return nativeStageRequest{
		Role: role,
		PackagePath: filepath.Join(
			packages,
			role+".nbp",
		),
		KeyPath: filepath.Join(
			keys,
			role+".key",
		),
		Destination: filepath.Join(
			root,
			"staged",
		),
	}
}

func TestNativeStageBothRoles(t *testing.T) {
	for _, role := range []string{
		"iran",
		"foreign",
	} {
		t.Run(role, func(t *testing.T) {
			r := nativeStageFixture(t, role)

			if err := stageNativeInstallation(r); err != nil {
				t.Fatal(err)
			}

			for _, name := range roleFiles {
				path := filepath.Join(
					r.Destination,
					"config",
					name,
				)

				data, err := os.ReadFile(path)
				if err != nil || len(data) == 0 {
					t.Fatalf("missing staged file: %s", name)
				}
			}

			config, err := os.ReadFile(
				filepath.Join(
					r.Destination,
					"config",
					"config.json",
				),
			)

			if err != nil || !strings.Contains(
				string(config),
				"/etc/netbridge/node.key",
			) {
				t.Fatal("native configuration invalid")
			}

			unit, err := os.ReadFile(
				filepath.Join(
					r.Destination,
					nativeServiceName,
				),
			)

			expectedRole, _ := runtimeRole(role)

			if err != nil || !strings.Contains(
				string(unit),
				nativeCorePath+" "+expectedRole,
			) {
				t.Fatal("native service invalid")
			}

			if _, err := os.Stat(
				filepath.Join(
					r.Destination,
					"STAGING-ONLY.txt",
				),
			); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeStageWrongRole(t *testing.T) {
	r := nativeStageFixture(t, "iran")
	r.Role = "foreign"

	if err := stageNativeInstallation(r); err == nil {
		t.Fatal("wrong role accepted")
	}

	if _, err := os.Lstat(r.Destination); !os.IsNotExist(err) {
		t.Fatal("failed stage left destination")
	}
}

func TestNativeStageWrongKey(t *testing.T) {
	r := nativeStageFixture(t, "iran")
	other := nativeStageFixture(t, "iran")

	r.KeyPath = other.KeyPath

	if err := stageNativeInstallation(r); err == nil {
		t.Fatal("wrong key accepted")
	}

	if _, err := os.Lstat(r.Destination); !os.IsNotExist(err) {
		t.Fatal("failed stage left destination")
	}
}

func TestNativeStageExistingDestination(t *testing.T) {
	r := nativeStageFixture(t, "iran")

	if err := stageNativeInstallation(r); err != nil {
		t.Fatal(err)
	}

	if err := stageNativeInstallation(r); err == nil {
		t.Fatal("existing destination accepted")
	}

	data, err := os.ReadFile(
		filepath.Join(
			r.Destination,
			"config",
			"node.key",
		),
	)

	if err != nil || string(data) != "fixture-key" {
		t.Fatal("existing installation modified")
	}
}

func TestNativeStageTamperedPackage(t *testing.T) {
	r := nativeStageFixture(t, "foreign")

	data, err := os.ReadFile(r.PackagePath)
	if err != nil {
		t.Fatal(err)
	}

	data[len(data)-1] ^= 0x01

	if err := os.WriteFile(
		r.PackagePath,
		data,
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := stageNativeInstallation(r); err == nil {
		t.Fatal("tampered package accepted")
	}

	if _, err := os.Lstat(r.Destination); !os.IsNotExist(err) {
		t.Fatal("failed stage left destination")
	}
}
