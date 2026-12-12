package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Isolated laboratory reader. Production reader and
// production service restrictions remain unchanged.
func nativeLabProcessSample(
	work, unit, binary string,
) (releaseProcessSample, error) {
	var sample releaseProcessSample

	if os.Geteuid() != 0 {
		return sample, fmt.Errorf("root required")
	}

	if filepath.Dir(work) !=
		"/var/lib/netbridge-v1-install.MsvdrDVU" ||
		!strings.HasPrefix(
			filepath.Base(work), "native-",
		) {
		return sample, fmt.Errorf("unsafe laboratory")
	}

	if err := nativeTrustedDirectory(work); err != nil {
		return sample, err
	}

	prefix := "netbridge-lab-" +
		filepath.Base(work) + "-"

	if unit != prefix+"success.service" &&
		unit != prefix+"rollback.service" {
		return sample, fmt.Errorf("unsafe service")
	}

	relative, err := filepath.Rel(work, binary)

	if err != nil ||
		relative == "." ||
		strings.HasPrefix(relative, "..") ||
		filepath.Base(binary) != "active" {
		return sample, fmt.Errorf("unsafe binary")
	}

	if err := managedTrustedFile(binary, true); err != nil {
		return sample, err
	}

	readState := func() (map[string]string, error) {
		ctx, cancel := context.WithTimeout(
			context.Background(), 10*time.Second,
		)
		defer cancel()

		out, err := exec.CommandContext(
			ctx, "/usr/bin/systemctl",
			"show", unit,
			"-p", "LoadState",
			"-p", "ActiveState",
			"-p", "SubState",
			"-p", "MainPID",
			"-p", "NRestarts",
			"-p", "FragmentPath",
			"-p", "DropInPaths",
			"-p", "NeedDaemonReload",
		).CombinedOutput()

		if err != nil {
			return nil, fmt.Errorf(
				"service inspection: %w: %s",
				err, out,
			)
		}

		fields := make(map[string]string)

		for _, line := range strings.Split(
			strings.TrimSpace(string(out)), "\n",
		) {
			key, value, ok := strings.Cut(line, "=")

			if !ok {
				return nil, fmt.Errorf(
					"invalid service property",
				)
			}

			if _, exists := fields[key]; exists {
				return nil, fmt.Errorf(
					"duplicate service property",
				)
			}

			fields[key] = value
		}

		if fields["LoadState"] != "loaded" ||
			fields["FragmentPath"] !=
				filepath.Join("/run/systemd/system", unit) ||
			fields["DropInPaths"] != "" ||
			fields["NeedDaemonReload"] != "no" {
			return nil, fmt.Errorf(
				"unexpected service identity",
			)
		}

		return fields, nil
	}

	first, err := readState()

	if err != nil {
		return sample, err
	}

	pid, err := strconv.Atoi(first["MainPID"])

	if err != nil || pid <= 1 {
		return sample, fmt.Errorf("invalid process PID")
	}

	restarts, err := strconv.Atoi(first["NRestarts"])

	if err != nil || restarts < 0 {
		return sample, fmt.Errorf("invalid restart count")
	}

	data, err := readReleaseBuildArtifact(binary)

	if err != nil {
		return sample, err
	}

	processPath := fmt.Sprintf("/proc/%d/exe", pid)

	file, err := os.Open(processPath)

	if err != nil {
		return sample, err
	}

	defer file.Close()

	info, err := file.Stat()

	if err != nil {
		return sample, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() <= 0 ||
		info.Size() > releaseArtifactLimit {
		return sample, fmt.Errorf(
			"invalid process executable",
		)
	}

	hash := sha256.New()

	count, err := io.Copy(
		hash,
		io.LimitReader(file, releaseArtifactLimit+1),
	)

	if err != nil {
		return sample, err
	}

	if count != info.Size() {
		return sample, fmt.Errorf(
			"process executable size changed",
		)
	}

	second, err := readState()

	if err != nil {
		return sample, err
	}

	for key, value := range first {
		if second[key] != value {
			return sample, fmt.Errorf(
				"service changed during inspection",
			)
		}
	}

	after, err := readReleaseBuildArtifact(binary)

	if err != nil {
		return sample, err
	}

	if releaseDataDigest(after) !=
		releaseDataDigest(data) {
		return sample, fmt.Errorf(
			"disk executable changed during inspection",
		)
	}

	return releaseProcessSample{
		ActiveState:   first["ActiveState"],
		SubState:      first["SubState"],
		PID:           pid,
		Restarts:      restarts,
		DiskSHA256:    releaseDataDigest(data),
		ProcessSHA256: hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

func TestReleaseNativeDurableSystemd(t *testing.T) {
	if os.Getenv("NETBRIDGE_NATIVE_DURABLE_TEST") != "YES" {
		t.Skip("isolated native runtime required")
	}

	if os.Geteuid() != 0 {
		t.Fatal("root required")
	}

	const lab = "/var/lib/netbridge-v1-install.MsvdrDVU"

	work := os.Getenv("NETBRIDGE_NATIVE_WORK")

	if filepath.Dir(work) != lab ||
		!strings.HasPrefix(filepath.Base(work), "native-") {
		t.Fatal("unsafe laboratory path")
	}

	if err := nativeTrustedDirectory(work); err != nil {
		t.Fatal(err)
	}

	for _, reject := range []bool{false, true} {
		name := "success"

		if reject {
			name = "rollback"
		}

		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp(
				work, "transaction-",
			)

			if err != nil {
				t.Fatal(err)
			}

			store := filepath.Join(dir, "versions")

			if err := os.Mkdir(store, 0700); err != nil {
				t.Fatal(err)
			}

			active := filepath.Join(dir, "active")

			// FIX: canonical signed artifact filename.
			artifactName, err := releaseArtifactName(
				"core", "linux", "amd64",
			)

			if err != nil {
				t.Fatal(err)
			}

			candidatePath := filepath.Join(
				dir, artifactName,
			)

			sleep, err := os.ReadFile("/usr/bin/sleep")

			if err != nil {
				t.Fatal(err)
			}

			previousData := append(
				append([]byte(nil), sleep...),
				[]byte("NETBRIDGE-PREVIOUS")...,
			)

			candidateData := append(
				append([]byte(nil), sleep...),
				[]byte("NETBRIDGE-CANDIDATE")...,
			)

			if err := os.WriteFile(
				active, previousData, 0700,
			); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(
				candidatePath, candidateData, 0700,
			); err != nil {
				t.Fatal(err)
			}

			previous := releaseDataDigest(previousData)
			candidate := releaseDataDigest(candidateData)

			public, private, err := ed25519.GenerateKey(
				rand.Reader,
			)

			if err != nil {
				t.Fatal(err)
			}

			defer clear(private)

			built, err := buildSignedRelease(
				"v.1.0.1",
				[]releaseBuildInput{{
					Component:    "core",
					Version:      "1.0.1",
					OS:           "linux",
					Arch:         "amd64",
					Path:         candidatePath,
					Protocol:     1,
					ConfigSchema: 1,
				}},
				private,
			)

			if err != nil {
				t.Fatal(err)
			}

			manifest, err := verifySignedReleaseManifest(
				built.Manifest,
				built.Signature,
				public,
			)

			if err != nil {
				t.Fatal(err)
			}

			if len(manifest.Artifacts) != 1 {
				t.Fatal("invalid artifact inventory")
			}

			t.Log("Canonical artifact and signature: PASS")

			request := releaseStageRequest{
				Store:           store,
				CurrentBinary:   active,
				CurrentSHA256:   previous,
				ExpectedRelease: "v.1.0.1",
				Update: releaseUpdateRequest{
					Component:      "core",
					OS:             "linux",
					Arch:           "amd64",
					CurrentVersion: "1.0.0",
					Protocol:       1,
					ConfigSchema:   1,
				},
			}

			update := releaseUpdateCandidate{
				Release:   "v.1.0.1",
				Artifact:  manifest.Artifacts[0],
				Manifest:  built.Manifest,
				Signature: built.Signature,
				Binary:    candidateData,
			}

			staged, err := stageVerifiedRelease(
				request, update, public,
			)

			if err != nil {
				t.Fatal(err)
			}

			t.Log("Verified release staging: PASS")

			unit := "netbridge-lab-" +
				filepath.Base(work) +
				"-" + name + ".service"

			unitPath := filepath.Join(
				"/run/systemd/system", unit,
			)

			command := func(args ...string) error {
				ctx, cancel := context.WithTimeout(
					context.Background(), 20*time.Second,
				)
				defer cancel()

				out, err := exec.CommandContext(
					ctx, "/usr/bin/systemctl", args...,
				).CombinedOutput()

				if err != nil {
					return fmt.Errorf(
						"systemctl %v: %w: %s",
						args, err, out,
					)
				}

				return nil
			}

			contents := fmt.Sprintf(
				"[Unit]\nDescription=NetBridge isolated test\n"+
					"[Service]\nType=simple\n"+
					"ExecStart=%s 600\n"+
					"Restart=no\nTimeoutStopSec=5\n",
				active,
			)

			file, err := os.OpenFile(
				unitPath,
				os.O_WRONLY|os.O_CREATE|os.O_EXCL,
				0644,
			)

			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				if err := command("stop", unit); err != nil {
					t.Error(err)
					return
				}

				if err := os.Remove(unitPath); err != nil {
					t.Error(err)
					return
				}

				if err := command("daemon-reload"); err != nil {
					t.Error(err)
				}
			})

			if _, err := file.WriteString(contents); err != nil {
				file.Close()
				t.Fatal(err)
			}

			if err := file.Close(); err != nil {
				t.Fatal(err)
			}

			if err := command("daemon-reload"); err != nil {
				t.Fatal(err)
			}

			if err := command("start", unit); err != nil {
				t.Fatal(err)
			}

			read := func() (releaseProcessSample, error) {
				return nativeLabProcessSample(
					work, unit, active,
				)
			}

			if err := verifyReleaseProcessHealth(
				previous, 5, read, time.Sleep,
			); err != nil {
				t.Fatal(err)
			}

			t.Log("Initial running executable: PASS")

			activations := 0

			makeBackend := func(
				rejectCandidate bool,
			) releaseDurableBackend {
				apply := releaseApplyBackend{
					Replace: atomicReleaseReplaceLinux,

					Validate: func(path string) error {
						if path != active {
							return fmt.Errorf(
								"unexpected executable path",
							)
						}

						data, err := readReleaseBuildArtifact(
							path,
						)

						if err != nil {
							return err
						}

						return validateReleaseELF(
							data, "amd64",
						)
					},

					Activate: func() error {
						if err := command(
							"restart", unit,
						); err != nil {
							return err
						}

						activations++

						return nil
					},

					Health: func() error {
						sample, err := read()

						if err != nil {
							return err
						}

						if rejectCandidate &&
							sample.ProcessSHA256 == candidate {
							return fmt.Errorf(
								"injected candidate health failure",
							)
						}

						return nil
					},
				}

				bound, err := bindReleaseProcessHealth(
					apply,
					previous,
					candidate,
					read,
					time.Sleep,
				)

				if err != nil {
					t.Fatal(err)
				}

				return newLinuxDurableReleaseBackend(
					bound,
				)
			}

			backend := makeBackend(reject)

			_, applyErr := applyDurableRelease(
				request, staged, public, backend,
			)

			expected := candidate
			phase := "committed"
			expectedActivations := 1

			if reject {
				expected = previous
				phase = "rolled-back"
				expectedActivations = 2

				if applyErr == nil {
					t.Fatal("candidate failure accepted")
				}

				t.Logf(
					"Expected candidate rejection: %v",
					applyErr,
				)

			} else if applyErr != nil {
				t.Fatal(applyErr)
			}

			if activations != expectedActivations {
				t.Fatalf(
					"unexpected activations: %d",
					activations,
				)
			}

			if err := verifyReleaseProcessHealth(
				expected, 5, read, time.Sleep,
			); err != nil {
				t.Fatal(err)
			}

			verified, err := loadVerifiedReleaseStage(
				request, staged, public,
			)

			if err != nil {
				t.Fatal(err)
			}

			journal, err := readDurableJournal(
				request, staged, verified,
			)

			if err != nil {
				t.Fatal(err)
			}

			if journal.Phase != phase {
				t.Fatalf(
					"unexpected phase: %s",
					journal.Phase,
				)
			}

			t.Logf("Real systemd %s: PASS", phase)

			before := activations

			for i := 0; i < 2; i++ {
				fresh := makeBackend(false)

				if _, err := recoverDurableRelease(
					request, staged, public, fresh,
				); err != nil {
					t.Fatal(err)
				}
			}

			if activations != before {
				t.Fatal(
					"terminal recovery restarted service",
				)
			}

			if err := verifyReleaseProcessHealth(
				expected, 5, read, time.Sleep,
			); err != nil {
				t.Fatal(err)
			}

			t.Log("Fresh backend recovery: PASS")
			t.Log("Running process identity: PASS")
			t.Log("Unnecessary restart prevention: PASS")
		})
	}
}
