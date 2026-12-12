package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestTrustedPublisherKey(t *testing.T) {
	key, err := trustedPublisherKey()

	if err != nil {
		t.Fatal(err)
	}

	if len(key) != ed25519.PublicKeySize {
		t.Fatal("invalid public key length")
	}

	if fmt.Sprintf("%x", sha256.Sum256(key)) !=
		pinnedPublisherFingerprint {
		t.Fatal("fingerprint mismatch")
	}

	key[0] ^= 0xff

	again, err := trustedPublisherKey()

	if err != nil {
		t.Fatal(err)
	}

	if key[0] == again[0] {
		t.Fatal("trust anchor was modified")
	}
}

func TestTrustedPublisherRejectsForeignSignature(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(private)

	manifest := []byte(`{"schema":1}`)

	signature := ed25519.Sign(private, manifest)

	if err := verifyTrustedPublisherManifest(
		manifest, signature,
	); err == nil {
		t.Fatal("foreign publisher accepted")
	}
}

func TestTrustedPublisherRejectsInvalidSignature(t *testing.T) {
	if err := verifyTrustedPublisherManifest(
		[]byte(`{"schema":1}`),
		make([]byte, ed25519.SignatureSize),
	); err == nil {
		t.Fatal("invalid signature accepted")
	}
}
