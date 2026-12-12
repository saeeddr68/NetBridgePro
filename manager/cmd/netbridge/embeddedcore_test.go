package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestEmbeddedCoreArchitectures(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		data, digest, err := readEmbeddedCore(arch)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateCoreDigest(data, digest); err != nil {
			t.Fatal(err)
		}
		if len(data) < 20 || string(data[:4]) != "\x7fELF" {
			t.Fatal("not a Linux ELF binary")
		}
		if data[4] != 2 || data[5] != 1 {
			t.Fatal("unexpected ELF format")
		}
		machine := uint16(data[18]) | uint16(data[19])<<8
		if arch == "amd64" && machine != 62 {
			t.Fatal("wrong AMD64 architecture")
		}
		if arch == "arm64" && machine != 183 {
			t.Fatal("wrong ARM64 architecture")
		}

		data[0] ^= 0xff
		if validateCoreDigest(data, digest) == nil {
			t.Fatal("corrupted core accepted")
		}
		clear(data)
	}
}

func TestEmbeddedCoreUnsupported(t *testing.T) {
	if _, _, err := readEmbeddedCore("386"); err == nil {
		t.Fatal("unsupported architecture accepted")
	}
}

func TestEmbeddedCoreNoManualInput(t *testing.T) {
	var out bytes.Buffer
	scanner := bufio.NewScanner(strings.NewReader(""))

	data, digest, ok := quickReadCore(scanner, &out)
	if !ok {
		t.Fatal(out.String())
	}
	defer clear(data)

	if !validOfflineDigest(digest) {
		t.Fatal("invalid digest")
	}

	if !strings.Contains(out.String(), "Core integrity: PASS") {
		t.Fatal("missing verification result")
	}
}
