package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

const autonomousGuardDeny = "autonomous-guard: ZNF_AUTONOMOUS=1, nobody is there to answer AskUserQuestion. Decide and write `Ruling: <decision> — <why> — <cost if wrong>`; only when the answer changes behaviour, scope or something hard to reverse, ask through `zenify await question --summary <what is unclear> --questions <abs path to JSON file>` (rules: znf skills/_shared/autonomous.md)."

// runAutonomousGuard is the exit-code core of the autonomous-guard PreToolUse hook (matcher
// AskUserQuestion): under ZNF_AUTONOMOUS=1 (exactly "1") it denies the call (message on stderr, exit 2);
// otherwise, on bad JSON or on any panic, it allows (0) like the other guards.
func runAutonomousGuard(stdin io.Reader, stderr io.Writer, getenv func(string) string) (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = 0
		}
	}()
	if getenv("ZNF_AUTONOMOUS") != "1" {
		return 0
	}
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return 0
	}
	var p struct {
		ToolName string `json:"tool_name"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || (p.ToolName != "" && p.ToolName != "AskUserQuestion") {
		return 0
	}
	_, _ = fmt.Fprintln(stderr, autonomousGuardDeny)
	return 2
}
