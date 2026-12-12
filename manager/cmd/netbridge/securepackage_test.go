package main

import (
	"bytes"
	"reflect"
	"testing"
)

func testRolePackage(role string) secureRolePackage {
	return secureRolePackage{
		Version: 1,
		Role:    role,
		Files: map[string][]byte{
			"config.json": []byte("test-config"),
			"ca.crt":      []byte("test-ca"),
			"node.crt":    []byte("test-cert"),
			"node.key":    []byte("test-private-key"),
		},
	}
}

func TestSecurePackageRoundTrip(t *testing.T) {
	for _, role := range []string{"iran", "foreign"} {
		t.Run(role, func(t *testing.T) {
			key, err := newPackageKey()
			if err != nil {
				t.Fatal(err)
			}
			defer clear(key)

			original := testRolePackage(role)

			encrypted, err := sealRolePackage(original, key)
			if err != nil {
				t.Fatal(err)
			}

			if bytes.Contains(
				encrypted,
				original.Files["node.key"],
			) {
				t.Fatal("plaintext key exposed")
			}

			decoded, err := openRolePackage(
				encrypted, key, role,
			)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(original, decoded) {
				t.Fatal("round-trip mismatch")
			}
		})
	}
}

func TestSecurePackageTamper(t *testing.T) {
	key, err := newPackageKey()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)

	data, err := sealRolePackage(
		testRolePackage("iran"), key,
	)
	if err != nil {
		t.Fatal(err)
	}

	for i := range data {
		modified := append([]byte{}, data...)
		modified[i] ^= 1

		if _, err := openRolePackage(
			modified, key, "iran",
		); err == nil {
			t.Fatalf("tampering accepted at byte %d", i)
		}
	}
}

func TestSecurePackageWrongKey(t *testing.T) {
	key := make([]byte, 32)
	wrong := make([]byte, 32)
	wrong[0] = 1

	data, err := sealRolePackage(
		testRolePackage("iran"), key,
	)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := openRolePackage(
		data, wrong, "iran",
	); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestSecurePackageWrongRole(t *testing.T) {
	key := make([]byte, 32)

	data, err := sealRolePackage(
		testRolePackage("iran"), key,
	)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := openRolePackage(
		data, key, "foreign",
	); err == nil {
		t.Fatal("wrong role accepted")
	}
}

func TestSecurePackageTruncation(t *testing.T) {
	key := make([]byte, 32)

	data, err := sealRolePackage(
		testRolePackage("foreign"), key,
	)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < len(data); i++ {
		if _, err := openRolePackage(
			data[:i], key, "foreign",
		); err == nil {
			t.Fatalf("truncated package accepted: %d", i)
		}
	}
}

func TestSecurePackageNonce(t *testing.T) {
	key := make([]byte, 32)
	p := testRolePackage("iran")

	first, err := sealRolePackage(p, key)
	if err != nil {
		t.Fatal(err)
	}

	second, err := sealRolePackage(p, key)
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(first, second) {
		t.Fatal("identical encrypted packages")
	}
}

func TestSecurePackageInvalidFiles(t *testing.T) {
	key := make([]byte, 32)

	for _, name := range []string{
		"../node.key",
		"/etc/passwd",
		"extra.txt",
	} {
		p := testRolePackage("iran")
		delete(p.Files, "node.key")
		p.Files[name] = []byte("invalid")

		if _, err := sealRolePackage(
			p, key,
		); err == nil {
			t.Fatal("invalid filename accepted")
		}
	}

	p := testRolePackage("iran")
	p.Files["node.key"] = nil

	if _, err := sealRolePackage(p, key); err == nil {
		t.Fatal("empty private key accepted")
	}

	p = testRolePackage("iran")
	p.Files["node.key"] = make(
		[]byte, maxPackageFileSize+1,
	)

	if _, err := sealRolePackage(p, key); err == nil {
		t.Fatal("oversized file accepted")
	}
}

func TestSecurePackageLimits(t *testing.T) {
	key := make([]byte, 32)

	if _, err := openRolePackage(
		make([]byte, maxPackageSize+1),
		key, "iran",
	); err == nil {
		t.Fatal("oversized package accepted")
	}

	if _, err := sealRolePackage(
		testRolePackage("iran"),
		make([]byte, 16),
	); err == nil {
		t.Fatal("short key accepted")
	}

	p := testRolePackage("iran")
	p.Version = 99

	if _, err := sealRolePackage(p, key); err == nil {
		t.Fatal("unsupported version accepted")
	}
}
