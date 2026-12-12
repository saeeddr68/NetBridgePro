package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
)

type releaseJournal struct {
	BinaryPath      string `json:"binary_path"`
	Schema          int    `json:"schema"`
	Stage           string `json:"stage"`
	Component       string `json:"component"`
	Release         string `json:"release"`
	PreviousSHA256  string `json:"previous_sha256"`
	CandidateSHA256 string `json:"candidate_sha256"`
	Phase           string `json:"phase"`
}

func newReleaseJournal(
	request releaseStageRequest,
	directory string,
	stage verifiedReleaseStage,
) (releaseJournal, error) {
	j := releaseJournal{
		BinaryPath:      request.CurrentBinary,
		Schema:          1,
		Stage:           filepath.Base(directory),
		Component:       stage.Record.Component,
		Release:         stage.Record.Release,
		PreviousSHA256:  stage.Record.PreviousSHA256,
		CandidateSHA256: stage.Record.CandidateSHA256,
		Phase:           "prepared",
	}
	return j, validateReleaseJournal(j, request, directory, stage)
}

func validReleaseJournalPhase(phase string) bool {
	switch phase {
	case "prepared", "replacing", "activating",
		"checking", "committed", "rolling-back",
		"rolled-back":
		return true
	}
	return false
}

func validateReleaseJournal(
	j releaseJournal,
	request releaseStageRequest,
	directory string,
	stage verifiedReleaseStage,
) error {
	if !filepath.IsAbs(directory) ||
		filepath.Clean(directory) != directory ||
		!sameBundlePath(filepath.Dir(directory), request.Store) {
		return fmt.Errorf("invalid journal stage path")
	}

	expected := stage.Candidate.Artifact.Component + "-" +
		stage.Candidate.Artifact.Version + "-" +
		stage.Candidate.Artifact.Arch

	if j.Schema != 1 || j.BinaryPath != request.CurrentBinary ||
		j.Stage != expected ||
		j.Stage != filepath.Base(directory) ||
		j.Component != request.Update.Component ||
		j.Component != stage.Record.Component ||
		j.Release != request.ExpectedRelease ||
		j.Release != stage.Record.Release ||
		j.PreviousSHA256 != request.CurrentSHA256 ||
		j.PreviousSHA256 != stage.Record.PreviousSHA256 ||
		j.CandidateSHA256 != stage.Record.CandidateSHA256 ||
		j.PreviousSHA256 == j.CandidateSHA256 ||
		!validReleaseJournalPhase(j.Phase) {
		return fmt.Errorf("journal identity mismatch")
	}

	return nil
}

func encodeReleaseJournal(j releaseJournal) ([]byte, error) {
	if j.Schema != 1 || !validReleaseJournalPhase(j.Phase) {
		return nil, fmt.Errorf("invalid journal")
	}
	return json.MarshalIndent(j, "", "  ")
}

func decodeReleaseJournal(data []byte) (releaseJournal, error) {
	var j releaseJournal

	if len(data) == 0 || len(data) > 16384 {
		return j, fmt.Errorf("invalid journal size")
	}

	if err := rejectReleaseDuplicateKeys(data); err != nil {
		return j, err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&j); err != nil {
		return j, err
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return j, fmt.Errorf("invalid journal trailing data")
	}

	if j.Schema != 1 || !validReleaseJournalPhase(j.Phase) {
		return j, fmt.Errorf("invalid journal state")
	}

	return j, nil
}

func advanceReleaseJournal(
	j releaseJournal,
	next string,
) (releaseJournal, error) {
	allowed := false

	switch j.Phase {
	case "prepared":
		allowed = next == "replacing" || next == "rolling-back"
	case "replacing":
		allowed = next == "activating" || next == "rolling-back"
	case "activating":
		allowed = next == "checking" || next == "rolling-back"
	case "checking":
		allowed = next == "committed" || next == "rolling-back"
	case "rolling-back":
		allowed = next == "rolled-back"
	}

	if !allowed {
		return j, fmt.Errorf("invalid journal transition")
	}

	j.Phase = next
	return j, nil
}

func releaseRecoveryDecision(
	j releaseJournal,
	installedSHA256 string,
) (string, error) {
	if !validReleaseJournalPhase(j.Phase) ||
		j.PreviousSHA256 == j.CandidateSHA256 {
		return "", fmt.Errorf("invalid recovery state")
	}

	if j.Phase == "committed" {
		if installedSHA256 != j.CandidateSHA256 {
			return "", fmt.Errorf("committed binary conflict")
		}
		return "verify-committed", nil
	}

	if j.Phase == "rolled-back" {
		if installedSHA256 != j.PreviousSHA256 {
			return "", fmt.Errorf("restored binary conflict")
		}
		return "verify-restored", nil
	}

	if installedSHA256 == j.PreviousSHA256 {
		return "verify-previous", nil
	}

	if installedSHA256 == j.CandidateSHA256 {
		if j.Phase == "prepared" {
			return "", fmt.Errorf("unexpected candidate binary")
		}
		return "restore-previous", nil
	}

	return "", fmt.Errorf("unknown installed binary; manual recovery required")
}
