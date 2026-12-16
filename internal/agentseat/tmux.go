package agentseat

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// TmuxRunner is the real Runner: one tmux session per run.
type TmuxRunner struct {
	// Run executes `tmux <args>`; nil runs the real binary.
	Run func(args ...string) ([]byte, error)
}

func (t TmuxRunner) tmux(args ...string) ([]byte, error) {
	if t.Run != nil {
		return t.Run(args...)
	}
	out, err := exec.Command("tmux", args...).CombinedOutput() //nolint:gosec // G204 -- fixed binary, argv built by the daemon
	if err != nil {
		return out, fmt.Errorf("tmux %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// LaunchScript is the shell script a session runs. The environment is exported in it (older tmux has no `new -e`)
// and the prompt is read from a file, so no quoting of free text is ever needed.
func LaunchScript(spec LaunchSpec) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	keys := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("export " + k + "=" + shQuote(spec.Env[k]) + "\n")
	}
	b.WriteString("exec claude")
	for _, a := range spec.Args {
		b.WriteString(" " + shQuote(a))
	}
	b.WriteString(` "$(cat ` + shQuote(spec.PromptFile) + `)"` + "\n")
	return b.String()
}

// Start writes the launch script and runs it in a detached tmux session whose cwd is spec.Dir.
func (t TmuxRunner) Start(spec LaunchSpec) (Session, error) {
	if err := os.WriteFile(spec.ScriptPath, []byte(LaunchScript(spec)), 0o700); err != nil { //nolint:gosec // G306 -- an executable script in the run's own directory
		return Session{}, err
	}
	// One shell-command word, quoted: tmux runs it through `sh -c`, so a HOME with spaces or `$` stays one path.
	if _, err := t.tmux("new-session", "-d", "-s", spec.Name, "-c", spec.Dir, shQuote(spec.ScriptPath)); err != nil {
		return Session{}, err
	}
	return Session{Name: spec.Name}, nil
}

// Inject types text into the session and submits it; a multi-line text arrives as one turn.
func (t TmuxRunner) Inject(s Session, text string) error {
	if _, err := t.tmux("send-keys", "-t", s.Name, "-l", "--", text); err != nil {
		return err
	}
	_, err := t.tmux("send-keys", "-t", s.Name, "Enter")
	return err
}

// Alive reports whether the session still exists.
func (t TmuxRunner) Alive(s Session) bool {
	_, err := t.tmux("has-session", "-t", "="+s.Name)
	return err == nil
}

// Kill ends the session.
func (t TmuxRunner) Kill(s Session) { _, _ = t.tmux("kill-session", "-t", "="+s.Name) }
