package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func settingsPath(home string) string {
	return filepath.Join(home, ".claude", "settings.json")
}

func writeSettings(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath(home), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// SC-3: existing user/orca/git-guard hooks are byte-preserved; only znf entries added.
func TestEnsureGlobalHooks_PreservesForeignHooks(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "zenify git-guard"}]}
    ]
  }
}`)
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	s := string(raw)
	if !strings.Contains(s, "zenify git-guard") {
		t.Fatal("git-guard hook was dropped")
	}
	if !strings.Contains(s, "zenify hooks-run docs-sync") {
		t.Fatal("znf docs-sync hook not injected")
	}
	if !strings.Contains(s, "zenify hooks-run session-start") {
		t.Fatal("znf session-start hook not injected")
	}
}

// SC-4: second run with nothing changed => 0 changes, byte-identical.
func TestEnsureGlobalHooks_Idempotent(t *testing.T) {
	home := t.TempDir()
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(settingsPath(home))
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(settingsPath(home))
	if string(first) != string(second) {
		t.Fatal("second run changed the file (not idempotent)")
	}
	if ch.Added != 0 || ch.Updated != 0 {
		t.Fatalf("second run reported changes: %+v", ch)
	}
}

// SC-5: malformed settings => skip + no overwrite, return Skipped.
func TestEnsureGlobalHooks_MalformedSkips(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{ this is not json `)
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err == nil {
		t.Fatal("expected error on malformed settings")
	}
	if !ch.Skipped {
		t.Fatal("expected Skipped=true")
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if string(raw) != `{ this is not json ` {
		t.Fatal("malformed file was overwritten")
	}
}

// FR-4.2: entry with marker but stale command => replaced, not duplicated.
func TestEnsureGlobalHooks_ReplacesStaleMarker(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "zenify hooks-run docs-sync --OLD"}]}
    ]
  }
}`)
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if strings.Contains(string(raw), "--OLD") {
		t.Fatal("stale marked command not replaced")
	}
	if strings.Count(string(raw), "zenify hooks-run docs-sync") != 1 {
		t.Fatal("docs-sync duplicated instead of replaced")
	}
	if ch.Updated == 0 {
		t.Fatal("expected Updated>0")
	}
}

// FR-4.4: byte-write must not HTML-escape matcher special chars.
func TestEnsureGlobalHooks_NoHTMLEscape(t *testing.T) {
	home := t.TempDir()
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if strings.Contains(string(raw), `&`) {
		t.Fatal("ampersand HTML-escaped; use Encoder.SetEscapeHTML(false)")
	}
	// PostToolUse matcher uses '|' which is safe, but assert file parses back.
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("output not valid json: %v", err)
	}
}

// FR-4.3 (part): dryRun does not write.
func TestEnsureGlobalHooks_DryRunNoWrite(t *testing.T) {
	home := t.TempDir()
	ch, err := EnsureGlobalHooks(UserSettings(home), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(settingsPath(home)); !os.IsNotExist(statErr) {
		t.Fatal("dryRun created/modified settings.json")
	}
	if ch.Added == 0 {
		t.Fatal("dryRun should still report planned Added>0")
	}
}

// Review fix round 1, finding 1 (Important) / round 2 rewrite: foreign
// top-level settings values must never be edited, reordered, or dropped —
// only the "hooks" subtree is decoded/normalized. An earlier version of this
// test seeded a "permissions" block that was already in canonical,
// alphabetically-sorted 2-space form, so it passed even against a
// map[string]any round-trip (which alphabetizes keys) — it asserted nothing
// that actually distinguishes the two approaches. This version seeds a
// foreign object with deliberately NON-alphabetical key order (zebra, alpha,
// mango) plus a nested array, and checks both content and order survive.
// Reverting EnsureGlobalHooks to decode/re-encode the whole root as
// map[string]any (instead of keeping foreign top-level values as
// json.RawMessage) would re-sort these keys to alpha, mango, zebra on
// marshal and break this test.
func TestEnsureGlobalHooks_PreservesForeignValueContentAndKeyOrder(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{
  "hooks": {},
  "permissions": {
    "zebra": 1,
    "alpha": 2,
    "mango": [3, 1, 4]
  }
}`)
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	s := string(raw)

	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("output not valid json: %v", err)
	}
	var perms map[string]json.RawMessage
	if err := json.Unmarshal(root["permissions"], &perms); err != nil {
		t.Fatalf("\"permissions\" missing or invalid: %v", err)
	}

	// Content: scalar values and nested array order unchanged.
	if string(perms["zebra"]) != "1" || string(perms["alpha"]) != "2" {
		t.Fatalf("scalar content changed: zebra=%s alpha=%s", perms["zebra"], perms["alpha"])
	}
	var mango []int
	if err := json.Unmarshal(perms["mango"], &mango); err != nil || len(mango) != 3 || mango[0] != 3 || mango[1] != 1 || mango[2] != 4 {
		t.Fatalf("nested array content/order changed: %v (err=%v)", mango, err)
	}

	// Key ORDER within the "permissions" object: source declared zebra, then
	// alpha, then mango. Assert the output preserves that exact order.
	iZebra := strings.Index(s, `"zebra"`)
	iAlpha := strings.Index(s, `"alpha"`)
	iMango := strings.Index(s, `"mango"`)
	if iZebra < 0 || iAlpha < 0 || iMango < 0 {
		t.Fatalf("expected keys missing from output:\n%s", s)
	}
	if iZebra >= iAlpha || iAlpha >= iMango {
		t.Fatalf("foreign object key order not preserved (want zebra<alpha<mango, got offsets %d,%d,%d):\n%s", iZebra, iAlpha, iMango, s)
	}
}

// Review fix round 1, finding 2 (Minor): file mode of a pre-existing
// settings.json must be preserved across a write, not silently narrowed to
// os.CreateTemp's default 0600.
func TestEnsureGlobalHooks_PreservesFileMode(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{}`)
	if err := os.Chmod(settingsPath(home), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	fi, err := os.Stat(settingsPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("file mode changed: got %o, want %o", fi.Mode().Perm(), 0o644)
	}
}

// SC-2: an observe-count entry planted under the old "Task" matcher moves to
// "Task|Agent"; a foreign hook sharing the old group stays; counted once as
// Updated; a second run is Unchanged.
func TestEnsureGlobalHooks_MigratesMatcher(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"hooks":{"PreToolUse":[
	  {"matcher":"Task","hooks":[
	    {"type":"command","command":"zenify hooks-run observe-count"},
	    {"type":"command","command":"echo foreign"}
	  ]}
	]}}`)
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Updated != 1 {
		t.Fatalf("Updated = %d, want 1 (migration counted once): %+v", ch.Updated, ch)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	var root struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	byMatcher := map[string][]string{}
	for _, g := range root.Hooks["PreToolUse"] {
		for _, h := range g.Hooks {
			byMatcher[g.Matcher] = append(byMatcher[g.Matcher], h.Command)
		}
	}
	if got := byMatcher["Task"]; len(got) != 1 || got[0] != "echo foreign" {
		t.Fatalf("old group must keep only the foreign hook, got %v", got)
	}
	if got := byMatcher["Task|Agent"]; len(got) != 1 || got[0] != "zenify hooks-run observe-count" {
		t.Fatalf("new group must hold observe-count, got %v", got)
	}

	ch2, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil {
		t.Fatal(err)
	}
	if ch2.Added != 0 || ch2.Updated != 0 {
		t.Fatalf("second run must be idempotent, got %+v", ch2)
	}
}

// FR-02.2: when the old group held only the znf entry, the emptied group is
// dropped rather than left as an empty matcher block.
func TestEnsureGlobalHooks_MigrationDropsEmptiedGroup(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"hooks":{"PreToolUse":[
	  {"matcher":"Task","hooks":[{"type":"command","command":"zenify hooks-run observe-count"}]}
	]}}`)
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if strings.Contains(string(raw), `"matcher": "Task"`) {
		t.Fatalf("emptied Task group must be removed:\n%s", raw)
	}
}

// Review fix round 1, finding 3 (Minor): a non-object "hooks" value (string,
// array, number, null) must never be replaced or dropped — fail-open the
// same way as malformed JSON.
func TestEnsureGlobalHooks_NonObjectHooksSkips(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"hooks": "not-an-object"}`)
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err == nil {
		t.Fatal("expected error on non-object \"hooks\"")
	}
	if !ch.Skipped {
		t.Fatal("expected Skipped=true")
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if string(raw) != `{"hooks": "not-an-object"}` {
		t.Fatal("settings.json was overwritten despite non-object \"hooks\"")
	}
}

// Review finding (ship): the harness renamed the subagent tool Task→Agent, so
// EVERY subagent-scoped matcher must name both — observe-meter does no tool
// filtering of its own and would otherwise silently drop all subagent output
// from the meter.
func TestZnfHookSpecs_SubagentMatchersNameBothToolNames(t *testing.T) {
	for _, s := range znfHookSpecs() {
		if s.ID != "observe-count" && s.ID != "observe-meter" {
			continue // only the subagent-scoped hooks must name both Task and Agent
		}
		parts := strings.Split(s.Matcher, "|")
		has := map[string]bool{}
		for _, p := range parts {
			has[p] = true
		}
		if !has["Task"] || !has["Agent"] {
			t.Fatalf("%s/%s matcher %q must name both Task and Agent", s.Event, s.ID, s.Matcher)
		}
	}
}

// SC-10 / FR-6.4: a foreign SessionStart entry (namph's personal
// session-git-state.sh) is untouched; both git-state entries are added.
func TestEnsureGlobalHooks_AddsGitStateKeepsPersonalScript(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "~/.claude/hooks/session-git-state.sh"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "~/.claude/hooks/session-git-state.sh --stop"}]}
    ]
  }
}`)
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	s := string(raw)
	for _, want := range []string{
		"~/.claude/hooks/session-git-state.sh\"",
		"~/.claude/hooks/session-git-state.sh --stop",
		"zenify hooks-run git-state\"",
		"zenify hooks-run git-state-stop",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("settings missing %q\n%s", want, s)
		}
	}
}

// FR-5.5: the wt-report hook is added exactly once, alongside the existing
// SessionStart entries, and a second run is a no-op.
func TestEnsureGlobalHooks_AddsWtReportOnce(t *testing.T) {
	home := t.TempDir()
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if n := strings.Count(string(raw), "zenify hooks-run wt-report"); n != 1 {
		t.Fatalf("wt-report entries = %d, want 1\n%s", n, raw)
	}
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil || ch.Added != 0 || ch.Updated != 0 {
		t.Fatalf("second run must be a no-op: %+v %v", ch, err)
	}
}

// SC-8: after EnsureGlobalHooks, PreToolUse holds exactly one Read group with
// the read-guard command, and a second run adds nothing.
func TestEnsureGlobalHooks_ReadGuardWired(t *testing.T) {
	home := t.TempDir()
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	var cmds []string
	for _, g := range root.Hooks["PreToolUse"] {
		if g.Matcher != "Read" {
			continue
		}
		for _, h := range g.Hooks {
			cmds = append(cmds, h.Command)
		}
	}
	if len(cmds) != 1 || cmds[0] != "zenify hooks-run read-guard" {
		t.Fatalf("Read group = %v, want exactly [zenify hooks-run read-guard]", cmds)
	}
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil || ch.Added != 0 || ch.Updated != 0 {
		t.Fatalf("second run must be idempotent: %+v %v", ch, err)
	}
}

// SC-13: after EnsureGlobalHooks, PreToolUse holds exactly one
// Write|Edit|NotebookEdit group with the write-guard command, and a second run
// adds nothing.
func TestEnsureGlobalHooks_WriteGuardWired(t *testing.T) {
	home := t.TempDir()
	if _, err := EnsureGlobalHooks(UserSettings(home), false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	var cmds []string
	for _, g := range root.Hooks["PreToolUse"] {
		if g.Matcher != "Write|Edit|NotebookEdit" {
			continue
		}
		for _, h := range g.Hooks {
			cmds = append(cmds, h.Command)
		}
	}
	if len(cmds) != 1 || cmds[0] != "zenify hooks-run write-guard" {
		t.Fatalf("Write|Edit|NotebookEdit group = %v, want exactly [zenify hooks-run write-guard]", cmds)
	}
	ch, err := EnsureGlobalHooks(UserSettings(home), false)
	if err != nil || ch.Added != 0 || ch.Updated != 0 {
		t.Fatalf("second run must be idempotent: %+v %v", ch, err)
	}
}

// write-guard is Claude-only: Codex drops it and keeps its 7 entries.
func TestCodexEntries_DropsWriteGuard(t *testing.T) {
	var claudeHas bool
	for _, s := range znfHookSpecs() {
		claudeHas = claudeHas || s.ID == "write-guard"
	}
	if !claudeHas {
		t.Fatal("znfHookSpecs must contain write-guard")
	}
	got := codexEntries(znfHookSpecs())
	for _, s := range got {
		if s.ID == "write-guard" {
			t.Fatalf("codexEntries must drop write-guard: %+v", got)
		}
	}
	if len(got) != 8 {
		t.Fatalf("codexEntries len = %d, want 8", len(got))
	}
	for _, s := range got {
		if s.ID == "autonomous-guard" {
			t.Fatalf("codexEntries must drop autonomous-guard (Codex has no AskUserQuestion): %+v", got)
		}
	}
}

func TestZnfHookSpecs_AutonomousGuard(t *testing.T) {
	var got []hookSpec
	for _, s := range znfHookSpecs() {
		if s.ID == "autonomous-guard" {
			got = append(got, s)
		}
	}
	if len(got) != 1 || got[0].Event != "PreToolUse" || got[0].Matcher != "AskUserQuestion" {
		t.Fatalf("want one PreToolUse AskUserQuestion autonomous-guard, got %+v", got)
	}
}

func TestZnfHookSpecs_PlaneGuard(t *testing.T) {
	var got []hookSpec
	for _, s := range znfHookSpecs() {
		if s.ID == "plane-guard" {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("want exactly one plane-guard spec, got %+v", got)
	}
	if got[0].Event != "PreToolUse" || got[0].Matcher != "mcp__zenify-plane__.*" {
		t.Fatalf("plane-guard spec = %+v", got[0])
	}
}

// A hooks.json holding JSON null is reported, never a panic.
func TestEnsureCodexHooksNullFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureCodexHooks(dir, false); err == nil {
		t.Fatal("want an error for a null hooks.json")
	}
}
