// Package execx is the seam for running external commands. Production code
// takes a Runner so tests can inject Fake and assert exactly what would run
// (including that `sudo` is never invoked).
package execx

import (
	"bytes"
	"os"
	"os/exec"
	"sync"
)

// Cmd describes one external command.
type Cmd struct {
	Name  string
	Args  []string
	Env   []string // extra KEY=VALUE entries, appended to os.Environ(); nil inherits only
	Dir   string
	Stdin []byte
}

// Runner runs external commands and resolves binaries on PATH.
type Runner interface {
	Run(c Cmd) (stdout, stderr []byte, err error)
	LookPath(name string) (string, error)
}

type realRunner struct{}

// Real returns the Runner backed by os/exec.
func Real() Runner { return realRunner{} }

func (realRunner) Run(c Cmd) ([]byte, []byte, error) {
	cmd := exec.Command(c.Name, c.Args...) //nolint:gosec // G204 -- callers pass fixed binaries and internally-computed args, never user-supplied shell input
	cmd.Dir = c.Dir
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func (realRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Fake is a Runner for tests. It records every Run call in Calls. A nil
// Handler succeeds with empty output. LookPath resolves from Paths and
// otherwise returns exec.ErrNotFound. Safe for concurrent use; read Calls
// only after the concurrent work has finished.
type Fake struct {
	Calls   []Cmd
	Handler func(Cmd) ([]byte, []byte, error)
	Paths   map[string]string

	mu sync.Mutex
}

// Run records c and delegates to Handler.
func (f *Fake) Run(c Cmd) ([]byte, []byte, error) {
	f.mu.Lock()
	f.Calls = append(f.Calls, c)
	h := f.Handler
	f.mu.Unlock()
	if h == nil {
		return nil, nil, nil
	}
	return h(c)
}

// LookPath resolves name from Paths.
func (f *Fake) LookPath(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p, ok := f.Paths[name]; ok {
		return p, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}
