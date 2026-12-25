package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// FR-3.4, FR-3.4a, FR-12.1: the shared reference names every track command and the off switch.
func TestTrackSharedDoc(t *testing.T) {
	s := syncedAsset(t, "skills/_shared/track.md")
	assertContainsAll(t, "track.md", s, []string{
		"zenify track start", "zenify track est", "zenify track ship", "zenify track fix",
		"zenify track ci", "zenify track end", "--watch", "--rollback", "--branch", "track: off",
		"--blocked-step", "znf:ci-watch", "step 4 \"Decide the response\"", "track id:", "do not run the fix section's `start` or `est`",
		"zenify ui-verify check", "forward that line verbatim to `znf:ship`", "do NOT invoke `Skill(znf:ci-watch)`", "original `track id:`", "one `--branch`",
		"## Onboard", "## Backlog", "--ref memory:", "onboard history --write", "start --from", "only after the user approves",
		"backlog add", "zenify track onboard memory",
		"zenify track stats --brief", "let the user pick", "take the next work item",
		"before any investigation", "end with `--pr <url>`", "--from <ledger id>", "is taken by", "`track id:` from `/fix`",
		"## Daily plan", "360", "zenify track plan set", "gh search prs --review-requested @me",
		"pass the code to the CLI as typed", "--kind task", "/znf:track",
		"`znf:pr-review` makes that call when it runs the loop; give it the same line",
		"elsewhere", "In another tab",
	})
}

// FR-12.2: the four skills already at the byte cap stay at their pinned size (cook/hotfix re-pinned by the Plane-key pointer, cook/fix again by the read-the-item pointer, cook/fix once more by the plane-auto pointer, ship by the move of its PR review loop to znf:pr-review, again by the ENGINE=project pointer, again by the agent+project one, again by the Figma-link pointer and again by the Python-area pointer; fix re-pinned by the wt-checks pointer; cook/ship by the verifier design-reference pointer).
func TestTrackLeavesCappedSkillsAlone(t *testing.T) {
	sizes := map[string]int64{"cook": 8191, "fix": 8192, "hotfix": 8191, "ship": 8182}
	for name, want := range sizes {
		fi, err := os.Stat(filepath.Join("assets", "znf", "skills", name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Size() != want {
			t.Errorf("%s/SKILL.md = %d bytes, want %d", name, fi.Size(), want)
		}
	}
}
