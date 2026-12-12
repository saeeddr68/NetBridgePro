package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const pinnedPublisherKeyHex = "57966743ff76876bc953360517ea02adfb5d946b9d866f93af9363447dc05392"
const pinnedPublisherFingerprint = "7d6e806bd535c7d96f1d9508cc768807d88d7154df72b9f0d130374e7526b295"

func trustedPublisherKey() (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(pinnedPublisherKeyHex)

	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid publisher trust anchor")
	}

	digest := sha256.Sum256(raw)

	if fmt.Sprintf("%x", digest) != pinnedPublisherFingerprint {
		return nil, fmt.Errorf("publisher fingerprint mismatch")
	}

	return ed25519.PublicKey(raw), nil
}

func verifyTrustedPublisherManifest(
	manifest, signature []byte,
) error {
	key, err := trustedPublisherKey()

	if err != nil {
		return err
	}

	_, err = verifySignedReleaseManifest(
		manifest, signature, key,
	)

	return err
}
