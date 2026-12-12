package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Backend operations must be idempotent and recoverable.
// No arbitrary commands are accepted by this interface.
type controlParticipantBackend interface {
	Stage(context.Context, string, []byte) error
	Activate(context.Context, string) error
	Check(context.Context, string) error
	Restore(context.Context, string) error
	Finalize(context.Context, string) error
}

type controlParticipantState struct {
	ID     string `json:"id"`
	Phase  string `json:"phase"`
	Digest string `json:"digest"`
}

type durableControlParticipant struct {
	mu      sync.Mutex
	dir     string
	role    string
	backend controlParticipantBackend
}

var _ controlParticipant = (*durableControlParticipant)(nil)

func controlParticipantAtomicWrite(
	path string, value any,
) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	dir := filepath.Dir(path)

	f, err := os.CreateTemp(dir, ".control-")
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

	if err := os.Rename(name, path); err != nil {
		return err
	}
	return controlSyncDirectory(dir)
}

func newDurableControlParticipant(
	dir, role string,
	backend controlParticipantBackend,
) (*durableControlParticipant, error) {
	if !filepath.IsAbs(dir) ||
		backend == nil ||
		(role != "Server" && role != "Client") {
		return nil, errors.New("invalid participant")
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() ||
		info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid participant directory")
	}

	return &durableControlParticipant{
		dir:     dir,
		role:    role,
		backend: backend,
	}, nil
}

func (p *durableControlParticipant) path(
	id string,
) (string, error) {
	if !controlJournalIDPattern.MatchString(id) {
		return "", errors.New("invalid transaction ID")
	}

	return filepath.Join(p.dir, id+".json"), nil
}

func (p *durableControlParticipant) read(
	id string,
) (controlParticipantState, error) {
	var state controlParticipantState

	path, err := p.path(id)
	if err != nil {
		return state, err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return state, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() > 16384 {
		return state, errors.New("invalid state file")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return state, err
	}

	if _, err := controlConfigObject(data); err != nil {
		return state, err
	}

	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}

	if state.ID != id {
		return state, errors.New("transaction mismatch")
	}

	switch state.Phase {
	case "staging", "prepared", "applying", "applied",
		"verified", "committing", "committed",
		"rolling_back", "rolled_back":
	default:
		return state, errors.New("invalid participant phase")
	}

	return state, nil
}

func (p *durableControlParticipant) save(
	state controlParticipantState,
) error {
	path, err := p.path(state.ID)
	if err != nil {
		return err
	}

	return controlParticipantAtomicWrite(path, state)
}

func (p *durableControlParticipant) guard(
	ctx context.Context,
	operation func() error,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	release, err := controlAcquireProcessLock(p.dir)
	if err != nil {
		return err
	}
	defer release()

	if err := ctx.Err(); err != nil {
		return err
	}

	return controlParticipantOperationGuard(p.dir, operation)
}

func (p *durableControlParticipant) checkPending(
	id string,
) error {
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		name := entry.Name()

		if len(name) != 37 ||
			filepath.Ext(name) != ".json" {
			continue
		}

		other := name[:32]

		if !controlJournalIDPattern.MatchString(other) {
			continue
		}

		if other == id {
			continue
		}

		state, err := p.read(other)
		if err != nil {
			return err
		}

		if state.Phase != "committed" &&
			state.Phase != "rolled_back" {
			return errors.New("another transaction is pending")
		}
	}

	return nil
}

func (p *durableControlParticipant) Prepare(
	ctx context.Context, id string, config []byte,
) error {
	return p.guard(ctx, func() error {
		if len(config) == 0 ||
			len(config) > controlTransportLimit/2 {
			return errors.New("invalid configuration size")
		}

		inventory, err := parseManagedPorts(config)
		if err != nil {
			return err
		}

		if inventory.Role != p.role {
			return errors.New("participant role mismatch")
		}

		if err := p.checkPending(id); err != nil {
			return err
		}

		digest := controlDigest(config)

		state, err := p.read(id)

		if err == nil {
			if state.Digest != digest {
				return errors.New("transaction payload changed")
			}

			switch state.Phase {
			case "prepared", "applied", "verified",
				"committing", "committed":
				return nil
			case "staging":
				// Resume interrupted staging.
			default:
				return errors.New("prepare rejected")
			}
		} else if errors.Is(err, os.ErrNotExist) {
			state = controlParticipantState{
				ID:     id,
				Phase:  "staging",
				Digest: digest,
			}

			if err := p.save(state); err != nil {
				return err
			}
		} else {
			return err
		}

		if err := p.backend.Stage(
			ctx, id, config,
		); err != nil {
			return err
		}

		state.Phase = "prepared"
		return p.save(state)
	})
}

func (p *durableControlParticipant) Apply(
	ctx context.Context, id string,
) error {
	return p.guard(ctx, func() error {
		state, err := p.read(id)
		if err != nil {
			return err
		}

		switch state.Phase {
		case "applied", "verified", "committing", "committed":
			return nil
		case "prepared", "applying":
		default:
			return errors.New("apply rejected")
		}

		state.Phase = "applying"
		if err := p.save(state); err != nil {
			return err
		}

		if err := p.backend.Activate(ctx, id); err != nil {
			return err
		}

		state.Phase = "applied"
		return p.save(state)
	})
}

func (p *durableControlParticipant) Verify(
	ctx context.Context, id string,
) error {
	return p.guard(ctx, func() error {
		state, err := p.read(id)
		if err != nil {
			return err
		}

		switch state.Phase {
		case "applied", "verified":
		default:
			return errors.New("verify rejected")
		}

		if err := p.backend.Check(ctx, id); err != nil {
			return err
		}

		state.Phase = "verified"
		return p.save(state)
	})
}

func (p *durableControlParticipant) Commit(
	ctx context.Context, id string,
) error {
	return p.guard(ctx, func() error {
		state, err := p.read(id)
		if err != nil {
			return err
		}

		if state.Phase == "committed" {
			return nil
		}

		if state.Phase != "verified" &&
			state.Phase != "committing" {
			return errors.New("commit rejected")
		}

		state.Phase = "committing"
		if err := p.save(state); err != nil {
			return err
		}

		if err := p.backend.Finalize(ctx, id); err != nil {
			return err
		}

		state.Phase = "committed"
		return p.save(state)
	})
}

func (p *durableControlParticipant) Rollback(
	ctx context.Context, id string,
) error {
	return p.guard(ctx, func() error {
		state, err := p.read(id)

		if errors.Is(err, os.ErrNotExist) {
			// Persist a tombstone so a delayed prepare
			// cannot resurrect an aborted transaction.
			return p.save(controlParticipantState{
				ID:    id,
				Phase: "rolled_back",
			})
		}

		if err != nil {
			return err
		}

		switch state.Phase {
		case "rolled_back":
			return nil
		case "committed", "committing":
			return errors.New("commit decision is irreversible")
		}

		state.Phase = "rolling_back"
		if err := p.save(state); err != nil {
			return err
		}

		if err := p.backend.Restore(ctx, id); err != nil {
			return err
		}

		state.Phase = "rolled_back"
		return p.save(state)
	})
}

func (p *durableControlParticipant) Status(
	ctx context.Context, id string,
) error {
	return p.guard(ctx, func() error {
		_, err := p.read(id)
		return err
	})
}

// A separate coordinator records the commit decision
// before asking either participant to finalize.
type controlDecisionRecord struct {
	ID       string `json:"id"`
	Decision string `json:"decision"`
}

type controlDecisionCoordinator struct {
	mu  sync.Mutex
	dir string
}

func (c *controlDecisionCoordinator) path() string {
	return filepath.Join(c.dir, "decision.json")
}

func (c *controlDecisionCoordinator) Execute(
	ctx context.Context,
	iran, foreign controlParticipant,
	iranConfig, foreignConfig []byte,
) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	release, err := controlAcquireProcessLock(c.dir)
	if err != nil {
		return "", err
	}
	defer release()

	if iran == nil || foreign == nil ||
		!filepath.IsAbs(c.dir) {
		return "", errors.New("invalid coordinator")
	}

	if _, err := os.Lstat(c.path()); err == nil {
		return "", errors.New("pending decision requires recovery")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	id, err := controlNewID()
	if err != nil {
		return "", err
	}

	record := controlDecisionRecord{
		ID:       id,
		Decision: "abort",
	}

	if err := controlParticipantAtomicWrite(
		c.path(), record,
	); err != nil {
		return id, err
	}

	var coordinator portCoordinator

	if err := coordinator.Execute(
		ctx, id, iran, foreign,
		iranConfig, foreignConfig,
	); err != nil {
		// Keep abort decision until recovery confirms
		// both participants have rolled back.
		return id, err
	}

	record.Decision = "commit"

	if err := controlParticipantAtomicWrite(
		c.path(), record,
	); err != nil {
		return id, err
	}

	return id, c.finish(ctx, record, iran, foreign)
}

func (c *controlDecisionCoordinator) finish(
	ctx context.Context,
	record controlDecisionRecord,
	iran, foreign controlParticipant,
) error {
	var result error

	for _, peer := range []controlParticipant{
		foreign, iran,
	} {
		var err error

		switch record.Decision {
		case "commit":
			err = peer.Commit(ctx, record.ID)
		case "abort":
			err = peer.Rollback(ctx, record.ID)
		default:
			return errors.New("invalid durable decision")
		}

		result = errors.Join(result, err)
	}

	if result != nil {
		return fmt.Errorf(
			"decision recovery required: %w", result,
		)
	}

	if err := os.Remove(c.path()); err != nil {
		return err
	}
	return controlSyncDirectory(c.dir)
}

func (c *controlDecisionCoordinator) Recover(
	ctx context.Context,
	iran, foreign controlParticipant,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	release, err := controlAcquireProcessLock(c.dir)
	if err != nil {
		return err
	}
	defer release()

	if iran == nil || foreign == nil ||
		!filepath.IsAbs(c.dir) {
		return errors.New("invalid coordinator")
	}

	info, err := os.Lstat(c.path())

	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() ||
		info.Size() > 16384 {
		return errors.New("invalid decision file")
	}

	data, err := os.ReadFile(c.path())
	if err != nil {
		return err
	}

	var record controlDecisionRecord

	if _, err := controlConfigObject(data); err != nil {
		return err
	}

	if err := json.Unmarshal(data, &record); err != nil {
		return err
	}

	if !controlJournalIDPattern.MatchString(record.ID) {
		return errors.New("invalid recovery transaction")
	}

	if err := controlSyncDirectory(c.dir); err != nil {
		return fmt.Errorf("decision durability uncertain: %w", err)
	}

	return c.finish(ctx, record, iran, foreign)
}
