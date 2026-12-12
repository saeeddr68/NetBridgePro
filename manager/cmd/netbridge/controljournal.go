package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

var controlJournalIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type controlJournalRecord struct {
	ID         string    `json:"id"`
	Phase      string    `json:"phase"`
	IranSHA    string    `json:"iran_sha256"`
	ForeignSHA string    `json:"foreign_sha256"`
	Updated    time.Time `json:"updated"`
}

type controlJournalStore struct {
	dir string
	mu  sync.Mutex
}

func controlNewID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func controlDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func controlOpenJournal(dir string) (
	*controlJournalStore, error,
) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("absolute directory required")
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid journal directory")
	}

	return &controlJournalStore{dir: dir}, nil
}

func (s *controlJournalStore) path(
	id string,
) (string, error) {
	if !controlJournalIDPattern.MatchString(id) {
		return "", errors.New("invalid transaction ID")
	}
	return filepath.Join(s.dir, id), nil
}

func controlValidPhase(phase string) bool {
	switch phase {
	case "created", "executing", "committed",
		"recovery_required", "rolled_back":
		return true
	}
	return false
}

func controlTerminalPhase(phase string) bool {
	return phase == "committed" ||
		phase == "rolled_back"
}

func controlTransitionAllowed(from, to string) bool {
	switch from {
	case "created":
		return to == "executing" ||
			to == "rolled_back"
	case "executing":
		return to == "committed" ||
			to == "recovery_required"
	case "recovery_required":
		return to == "rolled_back"
	}
	return false
}

func controlWriteRecord(
	dir string, record controlJournalRecord,
) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}

	f, err := os.CreateTemp(dir, ".journal-")
	if err != nil {
		return err
	}

	name := f.Name()
	defer os.Remove(name)
	defer f.Close()

	if err := f.Chmod(0600); err != nil {
		return err
	}

	if _, err := f.Write(data); err != nil {
		return err
	}

	if err := f.Sync(); err != nil {
		return err
	}

	if err := f.Close(); err != nil {
		return err
	}

	return os.Rename(name,
		filepath.Join(dir, "state.json"))
}

func (s *controlJournalStore) create(
	id string, iran, foreign []byte,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir, err := s.path(id)
	if err != nil {
		return err
	}

	// Exclusive creation rejects duplicate IDs.
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}

	record := controlJournalRecord{
		ID:         id,
		Phase:      "created",
		IranSHA:    controlDigest(iran),
		ForeignSHA: controlDigest(foreign),
		Updated:    time.Now().UTC(),
	}

	return controlWriteRecord(dir, record)
}

func (s *controlJournalStore) read(
	id string,
) (controlJournalRecord, error) {
	var record controlJournalRecord

	dir, err := s.path(id)
	if err != nil {
		return record, err
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return record, err
	}

	if !info.IsDir() ||
		info.Mode()&os.ModeSymlink != 0 {
		return record, errors.New("invalid transaction directory")
	}

	path := filepath.Join(dir, "state.json")

	info, err = os.Lstat(path)
	if err != nil {
		return record, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() > 16384 {
		return record, errors.New("invalid journal file")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return record, err
	}

	if err := json.Unmarshal(data, &record); err != nil {
		return record, err
	}

	if record.ID != id ||
		!controlValidPhase(record.Phase) {
		return record, errors.New("invalid journal record")
	}

	for _, digest := range []string{
		record.IranSHA, record.ForeignSHA,
	} {
		raw, err := hex.DecodeString(digest)
		if err != nil || len(raw) != 32 {
			return record, errors.New("invalid digest")
		}
	}

	return record, nil
}

func (s *controlJournalStore) advance(
	id, phase string,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.read(id)
	if err != nil {
		return err
	}

	if !controlTransitionAllowed(record.Phase, phase) {
		return fmt.Errorf(
			"invalid transition: %s -> %s",
			record.Phase, phase,
		)
	}

	record.Phase = phase
	record.Updated = time.Now().UTC()

	dir, err := s.path(id)
	if err != nil {
		return err
	}

	return controlWriteRecord(dir, record)
}

func (s *controlJournalStore) pending() (
	[]controlJournalRecord, error,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}

	var result []controlJournalRecord

	for _, entry := range entries {
		if !controlJournalIDPattern.MatchString(
			entry.Name(),
		) {
			continue
		}

		record, err := s.read(entry.Name())
		if err != nil {
			return nil, fmt.Errorf(
				"unreadable transaction %s: %w",
				entry.Name(), err,
			)
		}

		if !controlTerminalPhase(record.Phase) {
			result = append(result, record)
		}
	}

	return result, nil
}

// This wrapper records uncertainty rather than
// claiming that remote rollback always succeeded.
type durablePortCoordinator struct {
	mu          sync.Mutex
	store       *controlJournalStore
	coordinator portCoordinator
}

func (d *durablePortCoordinator) Execute(
	ctx context.Context,
	iran, foreign portCoordinatorPeer,
	iranConfig, foreignConfig []byte,
) (string, error) {
	if !d.mu.TryLock() {
		return "", errors.New("transaction busy")
	}
	defer d.mu.Unlock()

	if d.store == nil {
		return "", errors.New("journal unavailable")
	}

	pending, err := d.store.pending()
	if err != nil {
		return "", err
	}

	if len(pending) != 0 {
		return "", errors.New(
			"unfinished transaction requires recovery",
		)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	id, err := controlNewID()
	if err != nil {
		return "", err
	}

	if err := d.store.create(
		id, iranConfig, foreignConfig,
	); err != nil {
		return id, err
	}

	if err := d.store.advance(
		id, "executing",
	); err != nil {
		return id, err
	}

	err = d.coordinator.Execute(
		ctx, id, iran, foreign,
		iranConfig, foreignConfig,
	)

	if err != nil {
		journalErr := d.store.advance(
			id, "recovery_required",
		)
		return id, errors.Join(err, journalErr)
	}

	if err := d.store.advance(
		id, "committed",
	); err != nil {
		return id, fmt.Errorf(
			"operation verified but journal commit failed: %w",
			err,
		)
	}

	return id, nil
}
