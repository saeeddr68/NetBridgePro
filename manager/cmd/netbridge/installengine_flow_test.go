package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func nativeFlowFixture(
	t *testing.T,
	role string,
) nativeInstallRequest {
	t.Helper()

	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	nodePub, nodeKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "NetBridge Test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageDigitalSignature,
	}

	caDER, err := x509.CreateCertificate(
		rand.Reader, ca, ca, caPub, caKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	usage := x509.ExtKeyUsageServerAuth
	runtime := "server"

	if role == "foreign" {
		usage = x509.ExtKeyUsageClientAuth
		runtime = "client"
	}

	node := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: role},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
	}

	nodeDER, err := x509.CreateCertificate(
		rand.Reader, node, ca, nodePub, caKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(nodeKey)
	if err != nil {
		t.Fatal(err)
	}

	config := []byte(fmt.Sprintf(
		`{"role":%q,"mode":"mux","transport":"tcp-tls","tls":{}}`,
		runtime,
	))

	core := []byte("isolated test core fixture")
	digest := sha256.Sum256(core)

	return nativeInstallRequest{
		Role:   role,
		Core:   core,
		SHA256: hex.EncodeToString(digest[:]),
		Package: secureRolePackage{
			Version: 1,
			Role:    role,
			Files: map[string][]byte{
				"config.json": config,
				"ca.crt": pem.EncodeToMemory(
					&pem.Block{
						Type:  "CERTIFICATE",
						Bytes: caDER,
					},
				),
				"node.crt": pem.EncodeToMemory(
					&pem.Block{
						Type:  "CERTIFICATE",
						Bytes: nodeDER,
					},
				),
				"node.key": pem.EncodeToMemory(
					&pem.Block{
						Type:  "PRIVATE KEY",
						Bytes: keyDER,
					},
				),
			},
		},
	}
}

func nativeFlowLayout(root string) nativeInstallLayout {
	return nativeInstallLayout{
		ConfigDir: filepath.Join(root, "config"),
		CorePath:  filepath.Join(root, "core"),
		UnitPath:  filepath.Join(root, "service"),
		LockPath:  filepath.Join(root, "lock"),
	}
}

func TestNativeInstallFlowSuccess(t *testing.T) {
	for _, role := range []string{"iran", "foreign"} {
		t.Run(role, func(t *testing.T) {
			root := t.TempDir()
			layout := nativeFlowLayout(root)
			request := nativeFlowFixture(t, role)

			verified := false
			activated := false

			err := installNativeFiles(
				request,
				layout,
				func(core, config string) error {
					if core != layout.CorePath ||
						config != filepath.Join(
							layout.ConfigDir, "config.json",
						) {
						return fmt.Errorf("unexpected paths")
					}

					for _, path := range []string{core, config} {
						if _, err := os.Stat(path); err != nil {
							return err
						}
					}

					verified = true
					return nil
				},
				func(tx *nativeTransaction) error {
					if !verified {
						return fmt.Errorf("activation before verification")
					}

					if _, err := os.Stat(layout.UnitPath); err != nil {
						return err
					}

					activated = true
					return nil
				},
			)

			if err != nil || !verified || !activated {
				t.Fatalf("installation failed: %v", err)
			}

			for _, name := range roleFiles {
				if _, err := os.Stat(
					filepath.Join(layout.ConfigDir, name),
				); err != nil {
					t.Fatal(err)
				}
			}

			data, err := os.ReadFile(layout.CorePath)

			if err != nil || string(data) != string(request.Core) {
				t.Fatal("installed core mismatch")
			}

			if _, err := os.Lstat(layout.LockPath); !os.IsNotExist(err) {
				t.Fatal("installation lock retained")
			}
		})
	}
}

func TestNativeInstallFlowRollback(t *testing.T) {
	for _, role := range []string{"iran", "foreign"} {
		for _, failure := range []string{"verify", "activate"} {
			t.Run(role+"/"+failure, func(t *testing.T) {
				root := t.TempDir()
				layout := nativeFlowLayout(root)
				request := nativeFlowFixture(t, role)

				cleanupCalled := false
				activationCalled := false

				err := installNativeFiles(
					request,
					layout,
					func(string, string) error {
						if failure == "verify" {
							return fmt.Errorf("injected verify failure")
						}
						return nil
					},
					func(tx *nativeTransaction) error {
						activationCalled = true

						if err := tx.addUndo(
							"test activation cleanup",
							func() error {
								cleanupCalled = true
								return nil
							},
						); err != nil {
							return err
						}

						return fmt.Errorf("injected activation failure")
					},
				)

				if err == nil {
					t.Fatal("injected failure accepted")
				}

				if failure == "verify" && activationCalled {
					t.Fatal("activation after failed verification")
				}

				if failure == "activate" &&
					(!activationCalled || !cleanupCalled) {
					t.Fatal("activation cleanup missing")
				}

				entries, err := os.ReadDir(root)

				if err != nil || len(entries) != 0 {
					t.Fatalf("rollback left artifacts: %v", entries)
				}
			})
		}
	}
}

func TestNativeInstallFlowCertificateReject(t *testing.T) {
	root := t.TempDir()
	layout := nativeFlowLayout(root)
	request := nativeFlowFixture(t, "iran")

	request.Package.Files["node.key"] = []byte("invalid key")

	called := false

	err := installNativeFiles(
		request,
		layout,
		func(string, string) error {
			called = true
			return nil
		},
		func(*nativeTransaction) error {
			called = true
			return nil
		},
	)

	if err == nil || called {
		t.Fatal("invalid certificate reached installation")
	}

	entries, err := os.ReadDir(root)

	if err != nil || len(entries) != 0 {
		t.Fatal("invalid certificate created files")
	}
}

func TestNativeInstallFlowExistingFiles(t *testing.T) {
	root := t.TempDir()
	layout := nativeFlowLayout(root)
	request := nativeFlowFixture(t, "foreign")

	if err := os.WriteFile(
		layout.UnitPath, []byte("existing service"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	called := false

	err := installNativeFiles(
		request,
		layout,
		func(string, string) error {
			called = true
			return nil
		},
		func(*nativeTransaction) error {
			called = true
			return nil
		},
	)

	if err == nil || called {
		t.Fatal("existing installation accepted")
	}

	data, err := os.ReadFile(layout.UnitPath)

	if err != nil || string(data) != "existing service" {
		t.Fatal("existing service modified")
	}

	entries, err := os.ReadDir(root)

	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected installation artifacts")
	}
}
