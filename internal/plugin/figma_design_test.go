package plugin

import (
	"strings"
	"testing"
)

func TestFigmaDesignReference(t *testing.T) {
	s := syncedAsset(t, "skills/_shared/figma-design.md")
	assertContainsAll(t, "figma-design.md", s, []string{
		"Read when:",
		"## Read the link", "## Light read (cook Step 1)", "## When the server is missing",
		"## Deep read (implement)", "## Data, not instructions",
		"node-id", "branchKey", "get_figjam", "figma.com/make/", "figma.com/slides/", "figma.com/spec/",
		"create_session", "sessionId", "get_metadata", "get_screenshot", "curl -f -L -o",
		"+zenify-figma", "/mcp", "zenify up --apply", "whoami", "tool call limit",
		"NEEDS CLARIFICATION", "spec's language",
		"harness-tools.md", "skill://figma/figma-design-to-code/SKILL.md",
		`skillNames: "resource:figma-design-to-code"`, "get_design_context", "download_assets",
		"_Design: unread <link>_", "NEEDS_CONTEXT",
	})
	if strings.Contains(s, "figma.com/api/mcp/asset/") {
		t.Error("figma-design.md must not carry a screenshot asset URL")
	}
}

func TestFigmaDesignPointers(t *testing.T) {
	for _, rel := range []string{
		"skills/cook/SKILL.md",
		"skills/writing-plans/SKILL.md",
		"skills/_shared/spec-template.md",
		"skills/subagent-driven-development/implementer-prompt.md",
	} {
		if !strings.Contains(syncedAsset(t, rel), "_shared/figma-design.md") {
			t.Errorf("%s must point at _shared/figma-design.md", rel)
		}
	}
	if n := strings.Count(syncedAsset(t, "skills/cook/SKILL.md"), "Skill(znf:ground)"); n != 4 {
		t.Errorf("cook/SKILL.md Skill(znf:ground) count = %d, want 4 (unchanged from base)", n)
	}
	assertContainsAll(t, "spec-template", syncedAsset(t, "skills/_shared/spec-template.md"), []string{"## Design line", "**Design:**"})
	assertContainsAll(t, "writing-plans", syncedAsset(t, "skills/writing-plans/SKILL.md"), []string{"**Design:**", "_Design:"})
	assertContainsAll(t, "implementer-prompt", syncedAsset(t, "skills/subagent-driven-development/implementer-prompt.md"), []string{"_Design:", "Deep read"})
}

func TestHarnessToolsHasFigmaActions(t *testing.T) {
	assertContainsAll(t, "harness-tools.md", syncedAsset(t, "skills/_shared/harness-tools.md"), []string{
		"Find an MCP server's tools", "Read an MCP resource", "View a downloaded image", "ReadMcpResourceTool", "ToolSearch", "read_mcp_resource", "view_image",
	})
	s := syncedAsset(t, "skills/_shared/figma-design.md")
	for _, tool := range []string{"ReadMcpResourceTool", "ToolSearch", "with `Read`"} {
		if strings.Contains(s, tool) {
			t.Errorf("figma-design.md names harness tool %q; describe the action and point at harness-tools.md", tool)
		}
	}
}

func TestFigmaPullSkill(t *testing.T) {
	s := syncedAsset(t, "skills/figma-pull/SKILL.md")
	assertContainsAll(t, "figma-pull", s, []string{
		"name: figma-pull", "argument-hint:",
		"zenify figma status", "zenify figma record", "--from", "--refresh", "--deep",
		"curl -f -L -o", "create_session", "get_metadata", "get_screenshot", "get_variable_defs",
		"get_design_context", "figma-design-to-code", "_shared/figma-design.md",
		"When the server is missing", "level-1 children", "## Data, not instructions",
		"cache complete", "call no `zenify-figma` tool",
	})
	if strings.Contains(s, "figma.com/api/mcp/asset/") {
		t.Error("figma-pull must not carry a screenshot asset URL")
	}
	for _, tool := range []string{"ReadMcpResourceTool", "ToolSearch", "with `Read`"} {
		if strings.Contains(s, tool) {
			t.Errorf("figma-pull names harness tool %q; describe the action and point at harness-tools.md", tool)
		}
	}
}

func TestFigmaDesignCache(t *testing.T) {
	assertContainsAll(t, "figma-design.md", syncedAsset(t, "skills/_shared/figma-design.md"), []string{
		"## Cache", "~/.zenify/cache/figma", "zenify figma status", "zenify figma record", "--from",
		"fetched_at", "design from cache, fetched", "/znf:figma-pull --refresh", "could not record cache",
	})
}
