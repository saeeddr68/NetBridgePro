package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

type controlConfigHooks struct {
	Validate func(context.Context, string) error
	Activate func(context.Context) error
	Health   func(context.Context) error
}

type controlConfigSnapshot struct {
	ID           string `json:"id"`
	Original     []byte `json:"original"`
	Candidate    []byte `json:"candidate"`
	OriginalSHA  string `json:"original_sha256"`
	CandidateSHA string `json:"candidate_sha256"`
}

type controlConfigBackend struct {
	dir        string
	configPath string
	hooks      controlConfigHooks
}

var _ controlParticipantBackend = (*controlConfigBackend)(nil)

func newControlConfigBackend(
	dir, configPath string,
	hooks controlConfigHooks,
) (*controlConfigBackend, error) {
	if !filepath.IsAbs(dir) ||
		!filepath.IsAbs(configPath) ||
		hooks.Validate == nil ||
		hooks.Activate == nil ||
		hooks.Health == nil {
		return nil, errors.New("invalid backend settings")
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() ||
		info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid backend directory")
	}

	if _, err := controlConfigRead(
		configPath, managedMaxConfigSize,
	); err != nil {
		return nil, err
	}

	return &controlConfigBackend{
		dir:        dir,
		configPath: configPath,
		hooks:      hooks,
	}, nil
}

func controlConfigRead(
	path string, limit int,
) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() ||
		info.Size() <= 0 ||
		info.Size() > int64(limit) {
		return nil, errors.New("invalid configuration file")
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(
		io.LimitReader(f, int64(limit)+1),
	)
	if err != nil {
		return nil, err
	}

	if len(data) == 0 || len(data) > limit {
		return nil, errors.New("invalid file size")
	}

	return data, nil
}

// Reject duplicate JSON keys, including case variants.
func controlConfigJSONValue(
	d *json.Decoder, depth int,
) (any, error) {
	if depth > 64 {
		return nil, errors.New("JSON nesting limit exceeded")
	}

	token, err := d.Token()
	if err != nil {
		return nil, err
	}

	delimiter, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}

	switch delimiter {
	case '{':
		result := make(map[string]any)
		seen := make(map[string]bool)

		for d.More() {
			keyToken, err := d.Token()
			if err != nil {
				return nil, err
			}

			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("invalid JSON key")
			}

			folded := strings.ToLower(key)

			if seen[folded] {
				return nil, errors.New("duplicate JSON key")
			}

			seen[folded] = true

			value, err := controlConfigJSONValue(
				d, depth+1,
			)
			if err != nil {
				return nil, err
			}

			result[key] = value
		}

		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return nil, errors.New("invalid JSON object")
		}

		return result, nil

	case '[':
		result := make([]any, 0)

		for d.More() {
			value, err := controlConfigJSONValue(
				d, depth+1,
			)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}

		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return nil, errors.New("invalid JSON array")
		}

		return result, nil
	}

	return nil, errors.New("invalid JSON delimiter")
}

func controlConfigObject(
	data []byte,
) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()

	value, err := controlConfigJSONValue(d, 0)
	if err != nil {
		return nil, err
	}

	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON data")
	}

	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("JSON object required")
	}

	return object, nil
}

func controlConfigMappingOnly(
	original, candidate []byte,
) error {
	a, err := parseManagedPorts(original)
	if err != nil {
		return err
	}

	b, err := parseManagedPorts(candidate)
	if err != nil {
		return err
	}

	if a.Role != b.Role ||
		a.TunnelPort != b.TunnelPort {
		return errors.New("tunnel identity changed")
	}

	oldObject, err := controlConfigObject(original)
	if err != nil {
		return err
	}

	newObject, err := controlConfigObject(candidate)
	if err != nil {
		return err
	}

	oldMappings, ok := oldObject["mappings"].([]any)
	if !ok {
		return errors.New("original mappings missing")
	}

	newMappings, ok := newObject["mappings"].([]any)
	if !ok {
		return errors.New("candidate mappings missing")
	}

	delete(oldObject, "mappings")
	delete(newObject, "mappings")

	if !reflect.DeepEqual(oldObject, newObject) {
		return errors.New("protected configuration changed")
	}

	allowedNodes := make(map[string]bool)
	oldByName := make(map[string]map[string]any)

	for _, raw := range oldMappings {
		mapping, ok := raw.(map[string]any)
		if !ok {
			return errors.New("invalid original mapping")
		}

		name, _ := mapping["name"].(string)
		node, _ := mapping["node_id"].(string)

		allowedNodes[node] = true
		oldByName[name] = mapping
	}

	for _, raw := range newMappings {
		mapping, ok := raw.(map[string]any)
		if !ok {
			return errors.New("invalid candidate mapping")
		}

		name, _ := mapping["name"].(string)
		node, _ := mapping["node_id"].(string)

		if !allowedNodes[node] {
			return errors.New("unknown mapping node")
		}

		for key := range mapping {
			switch key {
			case "name", "node_id", "protocol",
				"listen", "target":
			default:
				return errors.New("unsupported mapping field")
			}
		}

		if old, exists := oldByName[name]; exists {
			if !reflect.DeepEqual(
				old["node_id"], mapping["node_id"],
			) {
				return errors.New("mapping ownership changed")
			}
		}
	}

	return nil
}

func (b *controlConfigBackend) snapshotPath(
	id string,
) (string, error) {
	if !controlJournalIDPattern.MatchString(id) {
		return "", errors.New("invalid transaction ID")
	}

	return filepath.Join(
		b.dir, id+".snapshot",
	), nil
}

func (b *controlConfigBackend) snapshot(
	id string,
) (controlConfigSnapshot, error) {
	var s controlConfigSnapshot

	path, err := b.snapshotPath(id)
	if err != nil {
		return s, err
	}

	data, err := controlConfigRead(
		path, 4*managedMaxConfigSize,
	)
	if err != nil {
		return s, err
	}

	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}

	if s.ID != id ||
		s.OriginalSHA != controlDigest(s.Original) ||
		s.CandidateSHA != controlDigest(s.Candidate) {
		return s, errors.New("snapshot integrity failure")
	}

	if err := controlConfigMappingOnly(
		s.Original, s.Candidate,
	); err != nil {
		return s, err
	}

	return s, nil
}

func controlConfigTemp(
	dir string, data []byte,
) (string, error) {
	f, err := os.CreateTemp(dir, ".nbp-config-")
	if err != nil {
		return "", err
	}

	path := f.Name()
	success := false

	defer func() {
		f.Close()
		if !success {
			os.Remove(path)
		}
	}()

	if err := f.Chmod(0600); err != nil {
		return "", err
	}

	if _, err := f.Write(data); err != nil {
		return "", err
	}

	if err := f.Sync(); err != nil {
		return "", err
	}

	if err := f.Close(); err != nil {
		return "", err
	}

	success = true
	return path, nil
}

func (b *controlConfigBackend) validate(
	ctx context.Context, data []byte,
) error {
	path, err := controlConfigTemp(
		filepath.Dir(b.configPath), data,
	)
	if err != nil {
		return err
	}

	defer os.Remove(path)

	return b.hooks.Validate(ctx, path)
}

func (b *controlConfigBackend) Stage(
	ctx context.Context, id string, candidate []byte,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	path, err := b.snapshotPath(id)
	if err != nil {
		return err
	}

	current, err := controlConfigRead(
		b.configPath, managedMaxConfigSize,
	)
	if err != nil {
		return err
	}

	existing, err := b.snapshot(id)

	if err == nil {
		if existing.CandidateSHA != controlDigest(candidate) ||
			existing.OriginalSHA != controlDigest(current) {
			return errors.New("staged transaction changed")
		}

		return nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := controlConfigMappingOnly(
		current, candidate,
	); err != nil {
		return err
	}

	if err := b.validate(ctx, current); err != nil {
		return err
	}

	if err := b.validate(ctx, candidate); err != nil {
		return err
	}

	s := controlConfigSnapshot{
		ID:           id,
		Original:     current,
		Candidate:    candidate,
		OriginalSHA:  controlDigest(current),
		CandidateSHA: controlDigest(candidate),
	}

	return controlParticipantAtomicWrite(path, s)
}

func (b *controlConfigBackend) replace(
	ctx context.Context,
	expected string,
	data []byte,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	path, err := controlConfigTemp(
		filepath.Dir(b.configPath), data,
	)
	if err != nil {
		return err
	}

	defer os.Remove(path)

	if err := b.hooks.Validate(ctx, path); err != nil {
		return err
	}

	current, err := controlConfigRead(
		b.configPath, managedMaxConfigSize,
	)
	if err != nil {
		return err
	}

	if controlDigest(current) != expected {
		return errors.New("configuration changed externally")
	}

	if err := os.Rename(path, b.configPath); err != nil {
		return err
	}

	return controlSyncDirectory(
		filepath.Dir(b.configPath),
	)
}

func (b *controlConfigBackend) Activate(
	ctx context.Context, id string,
) error {
	s, err := b.snapshot(id)
	if err != nil {
		return err
	}

	current, err := controlConfigRead(
		b.configPath, managedMaxConfigSize,
	)
	if err != nil {
		return err
	}

	digest := controlDigest(current)

	switch digest {
	case s.CandidateSHA:
		// Resume interrupted activation.
	case s.OriginalSHA:
		if err := b.replace(
			ctx, s.OriginalSHA, s.Candidate,
		); err != nil {
			return err
		}
	default:
		return errors.New("unexpected installed configuration")
	}

	return b.hooks.Activate(ctx)
}

func (b *controlConfigBackend) Check(
	ctx context.Context, id string,
) error {
	s, err := b.snapshot(id)
	if err != nil {
		return err
	}

	current, err := controlConfigRead(
		b.configPath, managedMaxConfigSize,
	)
	if err != nil {
		return err
	}

	if controlDigest(current) != s.CandidateSHA {
		return errors.New("candidate not installed")
	}

	if err := b.hooks.Validate(
		ctx, b.configPath,
	); err != nil {
		return err
	}

	return b.hooks.Health(ctx)
}

func (b *controlConfigBackend) Restore(
	ctx context.Context, id string,
) error {
	s, err := b.snapshot(id)

	if errors.Is(err, os.ErrNotExist) {
		// Stage did not finish; no activation was allowed.
		return nil
	}

	if err != nil {
		return err
	}

	current, err := controlConfigRead(
		b.configPath, managedMaxConfigSize,
	)
	if err != nil {
		return err
	}

	digest := controlDigest(current)

	switch digest {
	case s.OriginalSHA:
		// Resume interrupted rollback.
	case s.CandidateSHA:
		if err := b.replace(
			ctx, s.CandidateSHA, s.Original,
		); err != nil {
			return err
		}
	default:
		return errors.New("rollback blocked by external change")
	}

	if err := b.hooks.Activate(ctx); err != nil {
		return err
	}

	return b.hooks.Health(ctx)
}

func (b *controlConfigBackend) Finalize(
	ctx context.Context, id string,
) error {
	// Retain snapshot until durable participant state
	// is committed. Cleanup belongs to a later GC step.
	return b.Check(ctx, id)
}
