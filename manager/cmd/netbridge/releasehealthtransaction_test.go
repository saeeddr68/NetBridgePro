package main

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestReleaseHealthFullTransaction(t *testing.T) {
	for _, rejectCandidate := range []bool{
		false, true,
	} {
		name := "successful-update"

		if rejectCandidate {
			name = "health-failure-rollback"
		}

		t.Run(name, func(t *testing.T) {
			request, directory, key :=
				releaseApplyFixture(t)

			stage, err := loadVerifiedReleaseStage(
				request, directory, key,
			)

			if err != nil {
				t.Fatal(err)
			}

			previous := stage.Record.PreviousSHA256
			candidate := stage.Record.CandidateSHA256

			running := previous
			pid := 100
			activations := 0

			backend := releaseDurableTestBackend()

			backend.Apply.Activate = func() error {
				data, err := os.ReadFile(
					request.CurrentBinary,
				)

				if err != nil {
					return err
				}

				running = releaseDataDigest(data)
				pid++
				activations++

				return nil
			}

			read := func() (releaseProcessSample, error) {
				data, err := os.ReadFile(
					request.CurrentBinary,
				)

				if err != nil {
					return releaseProcessSample{}, err
				}

				if rejectCandidate &&
					running == candidate {
					return releaseProcessSample{},
						fmt.Errorf(
							"candidate health rejected",
						)
				}

				return releaseProcessSample{
					ActiveState:   "active",
					SubState:      "running",
					PID:           pid,
					Restarts:      0,
					DiskSHA256:    releaseDataDigest(data),
					ProcessSHA256: running,
				}, nil
			}

			backend.Apply, err = bindReleaseProcessHealth(
				backend.Apply,
				previous,
				candidate,
				read,
				func(time.Duration) {},
			)

			if err != nil {
				t.Fatal(err)
			}

			_, applyErr := applyDurableRelease(
				request, directory, key, backend,
			)

			expected := candidate
			expectedPhase := "committed"

			if rejectCandidate {
				expected = previous
				expectedPhase = "rolled-back"

				if applyErr == nil {
					t.Fatal(
						"failed health accepted",
					)
				}

				if activations != 2 {
					t.Fatalf(
						"expected candidate and rollback activation, got %d",
						activations,
					)
				}
			} else {
				if applyErr != nil {
					t.Fatal(applyErr)
				}

				if activations != 1 {
					t.Fatal(
						"unexpected activation count",
					)
				}
			}

			data, err := os.ReadFile(
				request.CurrentBinary,
			)

			if err != nil {
				t.Fatal(err)
			}

			if releaseDataDigest(data) != expected ||
				running != expected {
				t.Fatal(
					"final executable identity mismatch",
				)
			}

			journal, err := readDurableJournal(
				request, directory, stage,
			)

			if err != nil {
				t.Fatal(err)
			}

			if journal.Phase != expectedPhase {
				t.Fatalf(
					"unexpected journal phase: %s",
					journal.Phase,
				)
			}

			t.Logf(
				"Durable phase %s: PASS",
				expectedPhase,
			)

			before := activations

			for i := 0; i < 3; i++ {
				_, err := recoverDurableRelease(
					request,
					directory,
					key,
					backend,
				)

				if err != nil {
					t.Fatal(err)
				}
			}

			if activations != before {
				t.Fatal(
					"terminal recovery restarted service",
				)
			}

			finalData, err := os.ReadFile(
				request.CurrentBinary,
			)

			if err != nil {
				t.Fatal(err)
			}

			if releaseDataDigest(finalData) != expected ||
				running != expected {
				t.Fatal(
					"recovery changed executable identity",
				)
			}

			t.Log("Final executable identity: PASS")
			t.Log("Repeated terminal recovery: PASS")
			t.Log("Unnecessary activation prevention: PASS")
		})
	}
}
