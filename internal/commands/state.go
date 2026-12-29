package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// targetState lives beside the ownership index in its own file, which older
// mtpm versions ignore.
type targetState struct {
	// TrustRevision is the highest policy revision used on this target. It only
	// rises, so that an older keyring cannot bring a revoked key back.
	TrustRevision uint64 `json:"trust_revision,omitempty"`
	// Verified records what the last successful install was checked with. An
	// unchanged locked install needs it to skip the network.
	Verified *verification `json:"verified,omitempty"`
}

// verification identifies the inputs of an install that the desired file and
// the lock do not cover.
type verification struct {
	Installer     string `json:"installer"`
	TrustRevision uint64 `json:"trust_revision"`
	Strict        bool   `json:"strict,omitempty"`
}

func statePath(p *profile) string {
	return filepath.Join(filepath.Dir(p.ownershipPath), "state.json")
}

func loadState(p *profile) (targetState, error) {
	var state targetState
	name := statePath(p)
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return state, fmt.Errorf("invalid target state at %q", name)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("invalid target state at %q: %w", name, err)
	}
	return state, nil
}

// saveState replaces the state atomically. The caller holds the target lock.
func saveState(p *profile, state targetState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	name := statePath(p)
	file, err := os.CreateTemp(filepath.Dir(name), "state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}
