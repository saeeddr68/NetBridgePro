package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type crashRuntimeInput struct {
	Request    releaseStageRequest
	Directory  string
	PublicKey  ed25519.PublicKey
	CrashPhase string
}

func crashRuntimeBackend() releaseDurableBackend {
	return newLinuxDurableReleaseBackend(
		releaseApplyBackend{
			Validate: func(string) error { return nil },
			Activate: func() error { return nil },
			Health:   func() error { return nil },
		},
	)
}

func crashRuntimeGuard(t *testing.T) string {
	t.Helper()

	if os.Getenv("NETBRIDGE_CRASH_TEST") != "YES" {
		t.Skip("isolated crash test not enabled")
	}

	if os.Geteuid() != 0 {
		t.Fatal("root required")
	}

	lab := os.Getenv("NETBRIDGE_CRASH_LAB")

	if lab != "/var/lib/netbridge-v1-install.MsvdrDVU" {
		t.Fatal("unexpected laboratory path")
	}

	if err := nativeTrustedDirectory(lab); err != nil {
		t.Fatal(err)
	}

	info, err := os.Lstat(lab)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("invalid laboratory permissions", err)
	}

	return lab
}

func TestReleaseCrashChild(t *testing.T) {
	if os.Getenv("NETBRIDGE_CRASH_CHILD") != "YES" {
		t.Skip("child process only")
	}

	lab := crashRuntimeGuard(t)

	inputPath := os.Getenv("NETBRIDGE_CRASH_INPUT")

	if !filepath.IsAbs(inputPath) ||
		filepath.Clean(inputPath) != inputPath {
		t.Fatal("invalid child input")
	}

	rel, err := filepath.Rel(lab, inputPath)
	if err != nil || rel == ".." ||
		len(rel) < 2 ||
		rel[:2] == ".." {
		t.Fatal("input outside laboratory")
	}

	data, err := readPrivateFile(inputPath, 65536)
	if err != nil {
		t.Fatal(err)
	}

	var input crashRuntimeInput

	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		input.Request.Store,
		input.Request.CurrentBinary,
		input.Directory,
	} {
		relative, err := filepath.Rel(lab, path)
		if err != nil ||
			relative == "." ||
			relative == ".." ||
			(len(relative) >= 2 && relative[:2] == "..") {
			t.Fatal("unsafe child path")
		}
	}

	backend := crashRuntimeBackend()
	persist := backend.Persist

	backend.Persist = func(
		directory string,
		j releaseJournal,
		initial bool,
	) error {
		if err := persist(directory, j, initial); err != nil {
			return err
		}

		if j.Phase == input.CrashPhase {
			fmt.Println("CRASH_BOUNDARY:", j.Phase)

			if err := syscall.Kill(
				os.Getpid(), syscall.SIGKILL,
			); err != nil {
				return err
			}

			return fmt.Errorf("SIGKILL unexpectedly returned")
		}

		return nil
	}

	status, err := applyDurableRelease(
		input.Request,
		input.Directory,
		input.PublicKey,
		backend,
	)

	t.Fatalf("child did not crash: %s %v", status, err)
}

func TestReleaseRealCrashRecovery(t *testing.T) {
	lab := crashRuntimeGuard(t)

	for _, phase := range []string{
		"prepared",
		"replacing",
		"activating",
		"checking",
		"committed",
	} {
		t.Run(phase, func(t *testing.T) {
			// The existing fixture uses t.TempDir.
			// Set TMPDIR so all fixture files remain in the lab.
			temporary := os.Getenv("TMPDIR")
			relative, err := filepath.Rel(lab, temporary)
			if err != nil || relative == "." ||
				relative == ".." ||
				(len(relative) >= 2 && relative[:2] == "..") {
				t.Fatal("unsafe temporary directory")
			}

			request, directory, public :=
				releaseApplyFixture(t)

			stage, err := loadVerifiedReleaseStage(
				request, directory, public,
			)
			if err != nil {
				t.Fatal(err)
			}

			input := crashRuntimeInput{
				Request:    request,
				Directory:  directory,
				PublicKey:  public,
				CrashPhase: phase,
			}

			data, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}

			inputPath := filepath.Join(
				t.TempDir(), "crash-input.json",
			)

			if err := writePrivateFile(
				inputPath, data,
			); err != nil {
				t.Fatal(err)
			}

			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(
				context.Background(), 20*time.Second,
			)
			defer cancel()

			child := exec.CommandContext(
				ctx, executable,
				"-test.run=^TestReleaseCrashChild$",
				"-test.v",
				"-test.count=1",
			)

			child.Env = append(
				os.Environ(),
				"NETBRIDGE_CRASH_CHILD=YES",
				"NETBRIDGE_CRASH_INPUT="+inputPath,
			)

			output, err := child.CombinedOutput()

			t.Log(string(output))

			exit, ok := err.(*exec.ExitError)
			if !ok || ctx.Err() != nil {
				t.Fatal("unexpected child exit", err)
			}

			status, ok := exit.Sys().(syscall.WaitStatus)

			if !ok || !status.Signaled() ||
				status.Signal() != syscall.SIGKILL {
				t.Fatal("child was not terminated by SIGKILL")
			}

			if !bytes.Contains(
				output,
				[]byte("CRASH_BOUNDARY: "+phase),
			) {
				t.Fatal("expected crash boundary not reached")
			}

			t.Log("Real SIGKILL: PASS")

			j, err := readDurableJournal(
				request, directory, stage,
			)

			if err != nil || j.Phase != phase {
				t.Fatal("persisted journal mismatch", err)
			}

			t.Log("Persisted journal: PASS")

			if err := withReleaseRecoveryLockLinux(
				request.Store,
				func() error { return nil },
			); err != nil {
				t.Fatal("kernel lock not released", err)
			}

			t.Log("Kernel lock release: PASS")

			actual, err := durableInstalledDigest(
				request.CurrentBinary,
			)
			if err != nil {
				t.Fatal(err)
			}

			expectedBefore := j.PreviousSHA256

			if phase == "activating" ||
				phase == "checking" ||
				phase == "committed" {
				expectedBefore = j.CandidateSHA256
			}

			if actual != expectedBefore {
				t.Fatal("unexpected pre-recovery binary")
			}

			backend := crashRuntimeBackend()

			result, err := recoverDurableRelease(
				request, directory, public, backend,
			)

			expectedResult := "rolled-back"
			expectedDigest := j.PreviousSHA256

			if phase == "committed" {
				expectedResult = "committed"
				expectedDigest = j.CandidateSHA256
			}

			if err != nil || result != expectedResult {
				t.Fatal("recovery failed", result, err)
			}

			actual, err = durableInstalledDigest(
				request.CurrentBinary,
			)

			if err != nil || actual != expectedDigest {
				t.Fatal("recovered binary mismatch", err)
			}

			t.Log("Recovered binary SHA256: PASS")

			result, err = recoverDurableRelease(
				request, directory, public, backend,
			)

			if err != nil || result != expectedResult {
				t.Fatal("repeat recovery failed", result, err)
			}

			t.Log("Idempotent recovery: PASS")

			unknown := []byte("unknown external binary")

			if err := os.WriteFile(
				request.CurrentBinary, unknown, 0700,
			); err != nil {
				t.Fatal(err)
			}

			if _, err := recoverDurableRelease(
				request, directory, public, backend,
			); err == nil {
				t.Fatal("unknown binary accepted")
			}

			actualBytes, err := os.ReadFile(
				request.CurrentBinary,
			)

			if err != nil ||
				!bytes.Equal(actualBytes, unknown) {
				t.Fatal("unknown binary overwritten")
			}

			t.Log("Unknown binary protection: PASS")
		})
	}
}
