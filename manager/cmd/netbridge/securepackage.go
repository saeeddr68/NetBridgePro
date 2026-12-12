package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
)

const maxPackageSize = 1024 * 1024
const maxPackageFileSize = 128 * 1024
const packageMagic = "NBPK1"

type secureRolePackage struct {
	Version int               `json:"version"`
	Role    string            `json:"role"`
	Files   map[string][]byte `json:"files"`
}

func validPackageRole(role string) bool {
	return role == "iran" || role == "foreign"
}

func (p secureRolePackage) validate() error {
	if p.Version != 1 {
		return fmt.Errorf("unsupported package version")
	}

	if !validPackageRole(p.Role) {
		return fmt.Errorf("invalid package role")
	}

	required := []string{
		"config.json",
		"ca.crt",
		"node.crt",
		"node.key",
	}

	if len(p.Files) != len(required) {
		return fmt.Errorf("unexpected package file count")
	}

	for _, name := range required {
		data, ok := p.Files[name]

		if !ok || len(data) == 0 ||
			len(data) > maxPackageFileSize {
			return fmt.Errorf("invalid package file: %s", name)
		}
	}

	return nil
}

func newPackageKey() ([]byte, error) {
	key := make([]byte, 32)

	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}

	return key, nil
}

func packageCipher(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid package key length")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	return cipher.NewGCM(block)
}

func sealRolePackage(
	p secureRolePackage,
	key []byte,
) ([]byte, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}

	aead, err := packageCipher(key)
	if err != nil {
		return nil, err
	}

	plaintext, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}

	defer clear(plaintext)

	nonce := make([]byte, aead.NonceSize())

	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	header := []byte(packageMagic)
	result := append([]byte{}, header...)
	result = append(result, nonce...)

	result = aead.Seal(
		result,
		nonce,
		plaintext,
		header,
	)

	if len(result) > maxPackageSize {
		return nil, fmt.Errorf("package too large")
	}

	return result, nil
}

func openRolePackage(
	data []byte,
	key []byte,
	expectedRole string,
) (secureRolePackage, error) {
	var p secureRolePackage

	if !validPackageRole(expectedRole) {
		return p, fmt.Errorf("invalid expected role")
	}

	if len(data) > maxPackageSize {
		return p, fmt.Errorf("package too large")
	}

	aead, err := packageCipher(key)
	if err != nil {
		return p, err
	}

	header := []byte(packageMagic)
	offset := len(header) + aead.NonceSize()

	if len(data) < offset+aead.Overhead() {
		return p, fmt.Errorf("truncated package")
	}

	if !bytes.Equal(data[:len(header)], header) {
		return p, fmt.Errorf("invalid package header")
	}

	nonce := data[len(header):offset]

	plaintext, err := aead.Open(
		nil,
		nonce,
		data[offset:],
		header,
	)

	if err != nil {
		return p, fmt.Errorf("package authentication failed")
	}

	defer clear(plaintext)

	decoder := json.NewDecoder(bytes.NewReader(plaintext))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&p); err != nil {
		return secureRolePackage{}, fmt.Errorf("invalid package JSON")
	}

	var extra any

	if err := decoder.Decode(&extra); err != io.EOF {
		return secureRolePackage{}, fmt.Errorf("trailing package data")
	}

	if err := p.validate(); err != nil {
		return secureRolePackage{}, err
	}

	if p.Role != expectedRole {
		return secureRolePackage{}, fmt.Errorf("package role mismatch")
	}

	return p, nil
}
