package analyze

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const lumiClaude = "## Skills\n\n| Touching | Skill |\n|---|---|\n" +
	"| Qdrant, `search_points` | `svc-vector-conventions` |\n" +
	"| MA2 replay, `run_replay_turn` | `ma2-eval-replay` |\n" +
	"| Chat graph node | `chat-node-prompt-config` |\n" +
	"| ghost row | `never-created` |\n" +
	"Prose naming `not-in-table` is not a table row.\n"

func TestRepoSkills_TableRowsThatExistOnDisk(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"CLAUDE.md": lumiClaude,
		".claude/skills/svc-vector-conventions/SKILL.md":  "x",
		".claude/skills/ma2-eval-replay/SKILL.md":         "x",
		".claude/skills/chat-node-prompt-config/SKILL.md": "x",
		".claude/skills/not-in-table/SKILL.md":            "x",
	})
	got := RepoSkills(root)
	want := map[string]bool{"svc-vector-conventions": true, "ma2-eval-replay": true, "chat-node-prompt-config": true}
	if len(got) != len(want) {
		t.Fatalf("RepoSkills = %v, want %v", got, want)
	}
	for _, g := range got {
		if !want[g] {
			t.Errorf("unexpected skill %q (never-created / prose-only names must not count)", g)
		}
	}
}

func TestRepoSkills_MissingFilesNil(t *testing.T) {
	if got := RepoSkills(t.TempDir()); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

const planOneTask = "### Task 1\n_Requirements: FR-1_\n_Skills: chat-node-prompt-config, ma2-eval-replay_\n"

func hasKind(r Result, kind string) bool {
	for _, f := range r.Findings {
		if f.Kind == kind {
			return true
		}
	}
	return false
}

func TestAnalyzeWith_RepoSkillsAcceptedOthersStillFlagged(t *testing.T) {
	spec := "**FR-1.** X\n"
	if !hasKind(Analyze(spec, planOneTask), "unknown-skill") {
		t.Fatal("without repo skills the lumi skill names must stay unknown-skill")
	}
	if r := AnalyzeWith(spec, planOneTask, []string{"chat-node-prompt-config", "ma2-eval-replay"}); hasKind(r, "unknown-skill") {
		t.Fatalf("repo skills must be accepted: %+v", r.Findings)
	}
	if r := AnalyzeWith(spec, planOneTask, []string{"chat-node-prompt-config"}); !hasKind(r, "unknown-skill") {
		t.Fatal("a skill outside the repo list must still be flagged")
	}
}

func TestRepoDirFromPath(t *testing.T) {
	cases := map[string]string{
		"/ws/docs/plans/lumi-agent/2026-12-08-x.md": "/ws/repos/lumi-agent",
		"/ws/docs/specs/lumi-agent/x-design.md":     "/ws/repos/lumi-agent",
		"/ws/docs/plans/_cross/x.md":                "",
		"/tmp/plan.md":                              "",
		"docs/plans/lumi-agent/p.md":                "./repos/lumi-agent",
	}
	for in, want := range cases {
		if got := RepoDirFromPath(in); got != want {
			t.Errorf("RepoDirFromPath(%q) = %q, want %q", in, got, want)
		}
	}
}
