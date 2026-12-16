package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunAutonomousGuard(t *testing.T) {
	ask := `{"tool_name":"AskUserQuestion","tool_input":{}}`
	cases := []struct {
		name, env, payload string
		want               int
	}{
		{"unset allows", "", ask, 0},
		{"0 allows", "0", ask, 0},
		{"true is not 1", "true", ask, 0},
		{"1 denies", "1", ask, 2},
		{"1 with no tool_name denies", "1", `{}`, 2},
		{"1 other tool allows", "1", `{"tool_name":"Bash"}`, 0},
		{"1 bad json fails open", "1", `not json`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var e bytes.Buffer
			got := runAutonomousGuard(strings.NewReader(c.payload), &e, func(k string) string {
				if k == "ZNF_AUTONOMOUS" {
					return c.env
				}
				return ""
			})
			if got != c.want {
				t.Fatalf("code = %d, want %d", got, c.want)
			}
			if c.want == 2 && !strings.Contains(e.String(), "zenify await question") || c.want == 0 && e.Len() != 0 {
				t.Fatalf("stderr = %q", e.String())
			}
		})
	}
}

func TestHooksRun_AutonomousGuardNeedsNoWorkspace(t *testing.T) {
	old := autonomousGuardRun
	autonomousGuardRun = func() int { return 2 }
	t.Cleanup(func() { autonomousGuardRun = old })
	var buf bytes.Buffer
	if code := dispatchHook("autonomous-guard", "", &buf); code != 2 || buf.Len() != 0 {
		t.Fatalf("code = %d out = %q, want 2 and silence", code, buf.String())
	}
}

// Merging a PR is denied by git-guard whether or not the session is autonomous (an unattended worker
// must reach `zenify await irreversible`, never merge); so is a push to a deploy branch.
func TestGitGuard_MergeDeniedWithAndWithoutAutonomous(t *testing.T) {
	for _, env := range []string{"", "1"} {
		get := func(k string) string {
			if k == "ZNF_AUTONOMOUS" {
				return env
			}
			return ""
		}
		for _, cmd := range []string{"gh pr merge 481 --squash", "gh api -X PUT repos/o/r/pulls/481/merge"} {
			d := decideFromPayload([]byte(`{"cwd":"/tmp","tool_input":{"command":"`+cmd+`"}}`), get)
			if !d.Deny {
				t.Errorf("ZNF_AUTONOMOUS=%q %q: want deny", env, cmd)
			}
		}
	}
}
