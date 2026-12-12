package main

import (
	"bytes"
	"testing"
)

func releaseJournalFixture(t *testing.T) releaseJournal {
	t.Helper()

	request, directory, public := releaseApplyFixture(t)

	stage, err := loadVerifiedReleaseStage(
		request, directory, public,
	)
	if err != nil {
		t.Fatal(err)
	}

	j, err := newReleaseJournal(request, directory, stage)
	if err != nil {
		t.Fatal(err)
	}

	return j
}

func TestReleaseJournalRoundTrip(t *testing.T) {
	j := releaseJournalFixture(t)

	data, err := encodeReleaseJournal(j)
	if err != nil {
		t.Fatal(err)
	}

	actual, err := decodeReleaseJournal(data)
	if err != nil || actual != j {
		t.Fatal("journal round trip failed", err)
	}
}

func TestReleaseJournalTransitions(t *testing.T) {
	j := releaseJournalFixture(t)

	if _, err := advanceReleaseJournal(j, "committed"); err == nil {
		t.Fatal("invalid transition accepted")
	}

	for _, phase := range []string{
		"replacing", "activating", "checking", "committed",
	} {
		next, err := advanceReleaseJournal(j, phase)
		if err != nil {
			t.Fatal(err)
		}
		j = next
	}

	if _, err := advanceReleaseJournal(j, "rolling-back"); err == nil {
		t.Fatal("terminal transition accepted")
	}
}

func TestReleaseJournalStrictJSON(t *testing.T) {
	j := releaseJournalFixture(t)

	data, err := encodeReleaseJournal(j)
	if err != nil {
		t.Fatal(err)
	}

	for _, invalid := range [][]byte{
		[]byte(`{"schema":1,"schema":1,"phase":"prepared"}`),
		[]byte(`{"schema":1,"phase":"invalid"}`),
		[]byte(`{"schema":1,"phase":"prepared","unknown":1}`),
		bytes.Join([][]byte{data, []byte(`{}`)}, nil),
		make([]byte, 16385),
	} {
		if _, err := decodeReleaseJournal(invalid); err == nil {
			t.Fatal("invalid journal accepted")
		}
	}
}

func TestReleaseJournalRecoveryDecisions(t *testing.T) {
	j := releaseJournalFixture(t)

	for _, phase := range []string{
		"prepared", "replacing", "activating",
		"checking", "rolling-back", "committed", "rolled-back",
	} {
		t.Run(phase, func(t *testing.T) {
			current := j
			current.Phase = phase

			if _, err := releaseRecoveryDecision(
				current, "unknown-binary",
			); err == nil {
				t.Fatal("unknown binary accepted")
			}

			previous, previousErr := releaseRecoveryDecision(
				current, current.PreviousSHA256,
			)
			candidate, candidateErr := releaseRecoveryDecision(
				current, current.CandidateSHA256,
			)

			switch phase {
			case "prepared":
				if previousErr != nil ||
					previous != "verify-previous" ||
					candidateErr == nil {
					t.Fatal("prepared decision mismatch")
				}

			case "committed":
				if previousErr == nil || candidateErr != nil ||
					candidate != "verify-committed" {
					t.Fatal("commit decision mismatch")
				}

			case "rolled-back":
				if previousErr != nil || candidateErr == nil ||
					previous != "verify-restored" {
					t.Fatal("rollback decision mismatch")
				}

			default:
				if previousErr != nil || candidateErr != nil ||
					previous != "verify-previous" ||
					candidate != "restore-previous" {
					t.Fatal("recovery decision mismatch")
				}
			}
		})
	}
}
