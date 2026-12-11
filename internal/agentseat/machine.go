// Package agentseat holds what the personal-seat daemon (`zenify agent`) keeps
// on the developer's machine: the machine credential, the daemon's state file
// and the report a session's Stop hook builds.
package agentseat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Machine is this machine's seat credential. Secret is shown by zenie once, at
// registration; it is never printed or logged.
type Machine struct {
	ID     string `json:"machine_id"`
	Secret string `json:"machine_secret"`
	Name   string `json:"name"`
}

// Dir is the daemon's directory under the user's home.
func Dir(home string) string { return filepath.Join(home, ".zenify", "agent") }

func machinePath(home string) string { return filepath.Join(Dir(home), "machine.json") }

// Load reads machine.json; ok is false when this machine has none.
func Load(home string) (m Machine, ok bool, err error) {
	b, err := os.ReadFile(machinePath(home)) //nolint:gosec // G304 -- fixed file under the user's own home
	if errors.Is(err, fs.ErrNotExist) {
		return Machine{}, false, nil
	}
	if err != nil {
		return Machine{}, false, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return Machine{}, false, fmt.Errorf("%s: %w", machinePath(home), err)
	}
	if m.ID == "" || m.Secret == "" {
		return Machine{}, false, fmt.Errorf("%s: machine_id or machine_secret is empty", machinePath(home))
	}
	return m, true, nil
}

// Save writes machine.json with mode 0600 in a 0700 directory.
func Save(home string, m Machine) error {
	b, err := json.MarshalIndent(m, "", "  ") //nolint:gosec // G117 -- machine.json is the credential file itself, written 0600
	if err != nil {
		return err
	}
	return writeFile(machinePath(home), append(b, '\n'))
}

// Remove deletes machine.json; a missing file is not an error.
func Remove(home string) error {
	if err := os.Remove(machinePath(home)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// writeFile writes b to path as 0600 inside a 0700 directory, through a temp
// file and a rename so a reader never sees half a file.
func writeFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// State is what the serve loop writes to state.json for `zenify agent status`.
// Sandbox is "on" or "off (<reason>)".
type State struct {
	Polling bool   `json:"polling"`
	Reason  string `json:"reason,omitempty"`
	Sandbox string `json:"sandbox,omitempty"`
	RunID   string `json:"run_id,omitempty"`
	// Phase is the run's phase (running, awaiting, done): a restart recovers only a run that is not done.
	Phase     string    `json:"phase,omitempty"`
	Tmux      string    `json:"tmux,omitempty"`
	Worktree  string    `json:"worktree,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func statePath(home string) string { return filepath.Join(Dir(home), "state.json") }

// LoadState reads state.json; ok is false when the daemon never wrote one.
func LoadState(home string) (s State, ok bool, err error) {
	b, err := os.ReadFile(statePath(home)) //nolint:gosec // G304 -- fixed file under the user's own home
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, false, fmt.Errorf("%s: %w", statePath(home), err)
	}
	return s, true, nil
}

// SaveState writes state.json atomically.
func SaveState(home string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(statePath(home), append(b, '\n'))
}
