package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewSkill_Materialized_HasKeyParts(t *testing.T) {
	dest := t.TempDir()
	man := filepath.Join(dest, ".manifest.json")
	if _, err := Sync(dest, man); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "skills/review/SKILL.md"))
	if err != nil {
		t.Fatalf("review/SKILL.md not materialized: %v", err)
	}
	s := string(b)
	for _, want := range []string{
		"select-tier",    // calls the tier script
		"T1", "T2", "T3", // 3 tiers
		"PRE", "BUNDLE", "REVIEW", "VERIFY", // 4 seams
		"finding-schema.md",                    // references the shared schema
		"WT=<worktree>",                        // review of an uncommitted worktree from its own checkout
		"ls-files --others --exclude-standard", // untracked files count toward ADDED
		"core.quotePath=false",                 // Unicode file names must reach cat unescaped
	} {
		if !strings.Contains(s, want) {
			t.Errorf("review/SKILL.md missing %q", want)
		}
	}
}

func TestReviewSkill_M4bWiring(t *testing.T) {
	dest := t.TempDir()
	man := filepath.Join(dest, ".manifest.json")
	if _, err := Sync(dest, man); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	skill, err := os.ReadFile(filepath.Join(dest, "skills/review/SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	s := string(skill)
	for _, want := range []string{"mechanical-gate", "review-verify", "evidence", "Bash(zenify *)"} {
		if !strings.Contains(s, want) {
			t.Errorf("SKILL.md missing %q (M4b wiring)", want)
		}
	}
}

func TestReviewSkill_M4cWiring(t *testing.T) {
	dest := t.TempDir()
	man := filepath.Join(dest, ".manifest.json")
	if _, err := Sync(dest, man); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	skill := filepath.Join(dest, "skills", "review", "SKILL.md")
	b, err := os.ReadFile(skill)
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	s := string(b)
	for _, want := range []string{
		"review-bundle", // calls the bundler subcommand
		"BUNDLE",        // the seam has a name
		"2000",          // activation threshold
		"too-large",     // "split the PR" stop branch
		"per-bundle",    // review each bundle
	} {
		if !strings.Contains(s, want) {
			t.Errorf("SKILL.md missing M4c wiring: %q", want)
		}
	}
}

func TestShipStep5_DelegatesToReview(t *testing.T) {
	dest := t.TempDir()
	man := filepath.Join(dest, ".manifest.json")
	if _, err := Sync(dest, man); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dest, "skills/ship/SKILL.md"))
	if err != nil {
		t.Fatalf("ship/SKILL.md: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, "znf:review") {
		t.Error("ship step 5 does not yet delegate to znf:review")
	}
	if !strings.Contains(s, "root cause + Loop:/Regression: lines (/fix, /hotfix)") {
		t.Error("ship pack Intent does not carry Loop:/Regression: lines")
	}
}

func TestShipPRBody_MergeRisk(t *testing.T) {
	s := syncedAsset(t, "skills/ship/references/pr-message-language.md")
	assertContainsAll(t, "pr-message-language.md", s, []string{
		"merge risk", "one-way", "two-way", "_Blast-radius", "_Rollback",
		"migration", "shared data store", "end users", "publish",
	})
}

func TestMergeBaseAndDeclined(t *testing.T) {
	ship := syncedAsset(t, "skills/ship/SKILL.md")
	assertContainsAll(t, "ship/SKILL.md", ship, []string{"git merge-base", "Declined:", "$BASE"})
	if strings.Contains(ship, "<base>") {
		t.Error("ship/SKILL.md still has <base> placeholder")
	}
	sdd := syncedAsset(t, "skills/subagent-driven-development/SKILL.md")
	assertContainsAll(t, "sdd/SKILL.md", sdd, []string{"git merge-base", "Ruling:"})
	assertContainsAll(t, "reviewer-doctrine.md", syncedAsset(t, "skills/review/_shared/reviewer-doctrine.md"),
		[]string{"vision document", "Declined:", "claim"})
	assertContainsAll(t, "code-reviewer-template.md", syncedAsset(t, "skills/subagent-driven-development/code-reviewer-template.md"),
		[]string{"vision document", "Declined:"})
	if strings.Contains(syncedAsset(t, "skills/review/_shared/finding-schema.md"), "Declined") {
		t.Error("finding-schema.md must not mention Declined (machine-checked schema)")
	}
}

func TestReviewSkill_FourGatesIntentOpusT3(t *testing.T) {
	s := syncedAsset(t, "skills/review/SKILL.md")
	assertContainsAll(t, "review/SKILL.md", s, []string{
		"PRE", "BUNDLE", "REVIEW", "VERIFY", "contracts / intent", "all five on opus",
		"floors at T2", "reviewer-doctrine.md", "review-verify",
	})
	for _, gone := range []string{
		"review-doctrine", "review-advise-gate", "review-log", "review-changes.js",
		"adviser-prompt", "post-gates", "Agent Workflow", "Workflow tool", "## Advisory", "contracts / types",
	} {
		if strings.Contains(s, gone) {
			t.Errorf("review/SKILL.md still contains %q", gone)
		}
	}
	fs := syncedAsset(t, "skills/review/_shared/finding-schema.md")
	assertContainsAll(t, "finding-schema.md", fs, []string{"intent", "user's stated goal", "review-verify"})
	for _, gone := range []string{"contracts | types", "skeptic"} {
		if strings.Contains(fs, gone) {
			t.Errorf("finding-schema.md still contains %q", gone)
		}
	}
	d := syncedAsset(t, "skills/review/_shared/reviewer-doctrine.md")
	assertContainsAll(t, "reviewer-doctrine.md", d, []string{"CLAUDE.md", ".claude/rules/", "rule's file:line", "Python / AI diffs", "asyncio.to_thread", "SSRF", "Prompt injection", "expire_on_commit", "Bulk upsert"})
	lc := syncedAsset(t, "skills/review/references/lifecycle-and-t3.md")
	for _, gone := range []string{"POST", "review-advise-gate", "review-log", "review-changes.js"} {
		if strings.Contains(lc, gone) {
			t.Errorf("lifecycle-and-t3.md still contains %q", gone)
		}
	}
	bd := syncedAsset(t, "skills/review/references/bundling.md")
	for _, gone := range []string{"POST", "Degrade-safe"} {
		if strings.Contains(bd, gone) {
			t.Errorf("bundling.md still contains %q", gone)
		}
	}
}

func TestShipPRTitle_ZenKey(t *testing.T) {
	ship := syncedAsset(t, "skills/ship/SKILL.md")
	assertContainsAll(t, "ship/SKILL.md", ship, []string{"ZEN-<n>", "Part of ZEN-"})
	pr := syncedAsset(t, "skills/ship/references/pr-message-language.md")
	assertContainsAll(t, "pr-message-language.md", pr, []string{"(^|[/-])(zen|ops|<declared key>)-(\\d+)(-|$)", "OPS-38, OPS-32", "slug boundary", "frozen-12-x", "first wins", "ZEN-<n>", "Part of ZEN-<n>", "**Việc Plane:**", "ZEN-305, ZEN-306", "Liên quan", "never at the end"}) //znf:allow-lang
	st := syncedAsset(t, "skills/ship/references/stacked-ship.md")
	assertContainsAll(t, "stacked-ship.md", st, []string{"Part of <KEY>-<n>", "every layer except the top"})
}

func TestMergeBaseUsesWtBase(t *testing.T) {
	dest := t.TempDir()
	if _, err := Sync(dest, filepath.Join(dest, ".manifest.json")); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	for _, f := range []string{
		"skills/ship/SKILL.md",
		"skills/ship/references/gate-evidence.md",
		"skills/ship/references/ui-verification-notes.md",
		"skills/ship/references/stacked-ship.md",
		"skills/subagent-driven-development/SKILL.md",
	} {
		b, err := os.ReadFile(filepath.Join(dest, f))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		s := string(b)
		if !strings.Contains(s, `git merge-base "$(zenify wt base)" HEAD`) {
			t.Errorf("%s: missing `git merge-base \"$(zenify wt base)\" HEAD`", f)
		}
		if strings.Contains(s, "git merge-base <baseRef> HEAD") {
			t.Errorf("%s: still uses `git merge-base <baseRef> HEAD`", f)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dest, "skills/ship/references/stacked-ship.md"))
	head := strings.Join(strings.SplitN(string(b), "\n", 12)[6:8], "\n")
	if !strings.Contains(head, "Trunk is `baseRef`") {
		t.Errorf("stacked-ship.md lines 7-8 must keep `Trunk is `baseRef``; got %q", head)
	}
}

func TestPlaneKeyLine(t *testing.T) {
	pk := syncedAsset(t, "skills/_shared/plane-key.md")
	for _, want := range []string{"**Việc Plane:**", "zen-<a>-", "ops-<a>-", "Liên quan", "## Intent"} { //znf:allow-lang -- literal tag the shared reference must carry
		if !strings.Contains(pk, want) {
			t.Errorf("plane-key.md must contain %q", want)
		}
	}
	for _, rel := range []string{
		"skills/cook/references/worktree-and-handoff.md",
		"skills/fix/references/isolation.md",
		"skills/hotfix/SKILL.md",
		"skills/_shared/spec-template.md",
	} {
		if !strings.Contains(syncedAsset(t, rel), "plane-key.md") {
			t.Errorf("%s must point at plane-key.md", rel)
		}
	}
}
