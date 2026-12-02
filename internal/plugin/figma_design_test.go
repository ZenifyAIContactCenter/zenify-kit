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
		"ReadMcpResourceTool", "skill://figma/figma-design-to-code/SKILL.md",
		`skillNames: "resource:figma-design-to-code"`, "get_design_context", "download_assets",
		"_Design: unread <link>_", "NEEDS_CONTEXT",
	})
	if strings.Contains(s, "figma.com/api/mcp/asset/") {
		t.Error("figma-design.md must not carry a screenshot asset URL")
	}
}
