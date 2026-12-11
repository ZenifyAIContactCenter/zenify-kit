// Package agentseat holds the pure pieces of the personal-seat agent: session settings, write guard, service units.
package agentseat

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// SettingsOptions are the inputs for the per-run `claude --settings` file.
type SettingsOptions struct {
	Worktree     string
	GitCommonDir string
	OutDir       string
	Home         string
	// AwaitDir is where `zenify await` writes; empty means <Home>/.zenify/await.
	AwaitDir   string
	ExtraWrite []string
	RunID      string
	Exe        string // path of the zenify binary used in hook commands
	Sandbox    bool
}

// denyRules are blocked in every permission mode. No Edit(/**) / Write(/**) deny:
// deny beats allow, so it would block the worktree too (spec spike S2b). Writes are guarded by the hook.
var denyRules = []string{
	"Bash(ssh:*)",
	"Bash(scp:*)",
	"Bash(git push * staging*)",
	"Bash(git push * main*)",
	"Bash(git push * develop*)",
	"Bash(gh pr merge:*)",
	"Bash(zenify data run * --write*)",
}

type hookCmd struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type hookGroup struct {
	Matcher string    `json:"matcher,omitempty"`
	Hooks   []hookCmd `json:"hooks"`
}

// SessionSettings renders the JSON passed to `claude --settings`.
func SessionSettings(o SettingsOptions) ([]byte, error) {
	sandbox := map[string]any{"enabled": false}
	if o.Sandbox {
		await := o.AwaitDir
		if await == "" {
			await = filepath.Join(o.Home, ".zenify", "await")
		}
		allow := []string{o.Worktree, o.GitCommonDir, o.OutDir, await}
		allow = append(allow, o.ExtraWrite...)
		// Setting names: https://code.claude.com/docs/en/settings-reference (sandbox.failIfUnavailable,
		// sandbox.allowUnsandboxedCommands: "When it's false, Claude Code ignores [dangerouslyDisableSandbox]"),
		// sandbox.filesystem.allowWrite per https://code.claude.com/docs/en/sandboxing (via ctx7 /websites/code_claude).
		sandbox = map[string]any{
			"enabled":                  true,
			"failIfUnavailable":        true,
			"allowUnsandboxedCommands": false,
			"filesystem":               map[string]any{"allowWrite": allow},
		}
	}
	s := map[string]any{
		"sandbox":     sandbox,
		"permissions": map[string]any{"deny": denyRules},
		"hooks": map[string]any{
			"PreToolUse": []hookGroup{
				{
					Matcher: "Edit|Write|MultiEdit|NotebookEdit",
					Hooks:   []hookCmd{{Type: "command", Command: hookCommand(o.Exe, "guard", o.RunID)}},
				},
				{
					Matcher: "Bash",
					Hooks:   []hookCmd{{Type: "command", Command: hookCommand(o.Exe, "guard", o.RunID)}},
				},
			},
			"Stop": []hookGroup{{
				Hooks: []hookCmd{{Type: "command", Command: hookCommand(o.Exe, "report", o.RunID)}},
			}},
		},
	}
	return json.MarshalIndent(s, "", "  ")
}

func hookCommand(exe, sub, runID string) string {
	return shQuote(exe) + " agent " + sub + " --run " + shQuote(runID)
}

// shQuote returns s as one POSIX shell word; safe strings stay bare.
func shQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./:=@%+,") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// SandboxAvailable reports whether a Claude Code sandbox can run here, else a short reason.
// probe reads a file's contents; look resolves a binary on PATH.
func SandboxAvailable(goos string, probe func(path string) (string, error), look func(string) (string, error)) (bool, string) {
	switch goos {
	case "darwin":
		return true, ""
	case "linux":
		for _, bin := range []string{"bwrap", "socat"} {
			if _, err := look(bin); err != nil {
				return false, bin + " missing"
			}
		}
		if v, err := probe("/proc/sys/kernel/apparmor_restrict_unprivileged_userns"); err == nil && strings.TrimSpace(v) == "1" {
			return false, "apparmor restricts user namespaces"
		}
		return true, ""
	}
	return false, "unsupported os"
}
