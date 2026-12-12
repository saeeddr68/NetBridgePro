package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const maxManifest = 64 * 1024

func readBounded(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() < 1 ||
		info.Size() > limit {
		return nil, fmt.Errorf("invalid input file")
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("input changed")
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) != info.Size() {
		return nil, fmt.Errorf("input size changed")
	}

	return data, nil
}

func writeExclusive(path string, data []byte) error {
	file, err := os.OpenFile(
		path,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0600,
	)
	if err != nil {
		return err
	}

	ok := false

	defer func() {
		file.Close()
		if !ok {
			os.Remove(path)
		}
	}()

	n, err := file.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}

	if err := file.Sync(); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	ok = true
	return nil
}

func generate(directory string) error {
	directory, err := filepath.Abs(directory)
	if err != nil {
		return err
	}

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}

	defer clear(private)

	if err := os.Mkdir(directory, 0700); err != nil {
		return err
	}

	privatePath := filepath.Join(directory, "publisher.key")
	publicPath := filepath.Join(directory, "publisher.pub")

	ok := false

	defer func() {
		if !ok {
			os.Remove(privatePath)
			os.Remove(publicPath)
			os.Remove(directory)
		}
	}()

	if err := writeExclusive(privatePath, private); err != nil {
		return err
	}

	if err := writeExclusive(publicPath, public); err != nil {
		return err
	}

	ok = true

	fmt.Printf("Public key fingerprint: %x\n", sha256.Sum256(public))
	fmt.Println("Publisher key generation: PASS")

	return nil
}

func sign(keyPath, manifestPath, signaturePath string) error {
	raw, err := readBounded(keyPath, ed25519.PrivateKeySize)
	if err != nil {
		return err
	}
	defer clear(raw)

	if len(raw) != ed25519.PrivateKeySize {
		return fmt.Errorf("invalid private key size")
	}

	private := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	defer clear(private)

	if !bytes.Equal(raw, private) {
		return fmt.Errorf("invalid private key")
	}

	manifest, err := readBounded(manifestPath, maxManifest)
	if err != nil {
		return err
	}

	signature := ed25519.Sign(private, manifest)

	if !ed25519.Verify(
		private.Public().(ed25519.PublicKey),
		manifest,
		signature,
	) {
		return fmt.Errorf("signature self-check failed")
	}

	if err := writeExclusive(signaturePath, signature); err != nil {
		return err
	}

	fmt.Println("Manifest signing: PASS")
	return nil
}

func verify(keyPath, manifestPath, signaturePath string) error {
	public, err := readBounded(keyPath, ed25519.PublicKeySize)
	if err != nil {
		return err
	}

	if len(public) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid public key")
	}

	manifest, err := readBounded(manifestPath, maxManifest)
	if err != nil {
		return err
	}

	signature, err := readBounded(
		signaturePath,
		ed25519.SignatureSize,
	)
	if err != nil {
		return err
	}

	if len(signature) != ed25519.SignatureSize ||
		!ed25519.Verify(
			ed25519.PublicKey(public),
			manifest,
			signature,
		) {
		return fmt.Errorf("publisher signature rejected")
	}

	fmt.Println("Publisher signature: VERIFIED")
	return nil
}

func run(args []string) error {
	if len(args) == 2 && args[0] == "generate" {
		return generate(args[1])
	}

	if len(args) == 4 && args[0] == "sign" {
		return sign(args[1], args[2], args[3])
	}

	if len(args) == 4 && args[0] == "verify" {
		return verify(args[1], args[2], args[3])
	}

	return fmt.Errorf(
		"usage: publisher generate DIRECTORY | " +
			"sign PRIVATE MANIFEST SIGNATURE | " +
			"verify PUBLIC MANIFEST SIGNATURE",
	)
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
