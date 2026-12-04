package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func readAllow(t *testing.T, home string) []string {
	t.Helper()
	raw, err := os.ReadFile(settingsPath(home))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Permissions.Allow
}

func TestEnsureKitPermissions_UnionKeepsOrderAndDeny(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"permissions":{"allow":["Bash(git status)"],"deny":["Bash(rm *)"]},"model":"opus"}`)
	added, err := EnsureKitPermissions(UserKitTarget(home), false)
	if err != nil || added != len(KitAllowRules) {
		t.Fatalf("first run: added=%d err=%v", added, err)
	}
	added, err = EnsureKitPermissions(UserKitTarget(home), false)
	if err != nil || added != 0 {
		t.Fatalf("second run: added=%d err=%v", added, err)
	}
	allow := readAllow(t, home)
	if allow[0] != "Bash(git status)" {
		t.Fatalf("allow[0]=%q", allow[0])
	}
	for _, r := range KitAllowRules {
		n := 0
		for _, a := range allow {
			if a == r {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("rule %q appears %d times", r, n)
		}
	}
	raw, _ := os.ReadFile(settingsPath(home))
	var root map[string]json.RawMessage
	_ = json.Unmarshal(raw, &root)
	if string(root["model"]) != `"opus"` {
		t.Fatalf("model changed: %s", root["model"])
	}
	var perms map[string]json.RawMessage
	_ = json.Unmarshal(root["permissions"], &perms)
	if strings.Join(strings.Fields(string(perms["deny"])), "") != `["Bash(rm*)"]` {
		t.Fatalf("deny changed: %s", perms["deny"])
	}
}

func TestEnsureKitPermissions_NoFileCreates(t *testing.T) {
	home := t.TempDir()
	if _, err := EnsureKitPermissions(UserKitTarget(home), false); err != nil {
		t.Fatal(err)
	}
	if got := readAllow(t, home); !reflect.DeepEqual(got, KitAllowRules) {
		t.Fatalf("allow=%v", got)
	}
}

func TestEnsureKitPermissions_NonObjectPermissionsSkips(t *testing.T) {
	for _, body := range []string{`{"permissions":[]}`, `{"permissions":{"allow":"x"}}`} {
		home := t.TempDir()
		writeSettings(t, home, body)
		if _, err := EnsureKitPermissions(UserKitTarget(home), false); err == nil {
			t.Fatalf("%s: expected error", body)
		}
		raw, _ := os.ReadFile(settingsPath(home))
		if string(raw) != body {
			t.Fatalf("%s: file changed to %s", body, raw)
		}
	}
}

func TestEnsureKitPermissions_DryRunNoWrite(t *testing.T) {
	home := t.TempDir()
	body := `{"model":"opus"}`
	writeSettings(t, home, body)
	added, err := EnsureKitPermissions(UserKitTarget(home), true)
	if err != nil || added == 0 {
		t.Fatalf("added=%d err=%v", added, err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	if string(raw) != body {
		t.Fatalf("file changed: %s", raw)
	}
}

func TestEnsureKitPermissions_NoServerWideRule(t *testing.T) {
	for _, r := range KitAllowRules {
		if r == "mcp__playwright" || strings.Contains(r, "browser_run_code_unsafe") {
			t.Fatalf("forbidden rule %q", r)
		}
	}
}

func TestRemoveKitPermissions_KeepsPreexisting(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"permissions":{"allow":["Bash(zenify visual *)","Bash(git status)"]}}`)
	if _, err := EnsureKitPermissions(UserKitTarget(home), false); err != nil {
		t.Fatal(err)
	}
	removed, err := RemoveKitPermissions(UserKitTarget(home), false)
	if err != nil || removed != len(KitAllowRules)-1 {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	want := []string{"Bash(zenify visual *)", "Bash(git status)"}
	if got := readAllow(t, home); !reflect.DeepEqual(got, want) {
		t.Fatalf("allow=%v", got)
	}
}

func TestRemoveKitPermissions_NoRecord(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"permissions":{"allow":["Bash(zenify visual *)"]}}`)
	removed, err := RemoveKitPermissions(UserKitTarget(home), false)
	if removed != 0 || err == nil || !strings.Contains(err.Error(), "no kit-permissions record") {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
}

func TestEnsureKitPermissions_MalformedRecordErrorsUntouched(t *testing.T) {
	home := t.TempDir()
	body := `{"model":"opus"}`
	writeSettings(t, home, body)
	rec := kitPermissionsRecord(home)
	if err := os.MkdirAll(filepath.Dir(rec), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureKitPermissions(UserKitTarget(home), false); err == nil {
		t.Fatal("expected error for malformed record")
	}
	if raw, _ := os.ReadFile(settingsPath(home)); string(raw) != body {
		t.Fatalf("settings changed: %s", raw)
	}
	if raw, _ := os.ReadFile(rec); string(raw) != "{not json" {
		t.Fatalf("record changed: %s", raw)
	}
}

func TestEnsureKitPermissions_RespectsUserRemoval(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{}`)
	if _, err := EnsureKitPermissions(UserKitTarget(home), false); err != nil {
		t.Fatal(err)
	}
	const removed = "Bash(zenify visual *)"
	var kept []string
	for _, a := range readAllow(t, home) {
		if a != removed {
			kept = append(kept, a)
		}
	}
	body, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": kept}})
	writeSettings(t, home, string(body))
	added, err := EnsureKitPermissions(UserKitTarget(home), false)
	if err != nil || added != 0 {
		t.Fatalf("added=%d err=%v, want 0", added, err)
	}
	got := readAllow(t, home)
	if !reflect.DeepEqual(got, kept) {
		t.Fatalf("allow changed: %v", got)
	}
	rec, err := allowList.readRecord(home)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rec {
		if r == removed {
			found = true
		}
	}
	if !found {
		t.Fatalf("record lost %q: %v", removed, rec)
	}
}

func TestEnsureKitPermissions_SettingsWriteFailureRestoresRecord(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("relies on chmod denying writes")
	}
	for _, withPrev := range []bool{false, true} {
		home := t.TempDir()
		writeSettings(t, home, `{}`)
		rec := kitPermissionsRecord(home)
		var before []byte
		if withPrev {
			if err := os.MkdirAll(filepath.Dir(rec), 0o755); err != nil {
				t.Fatal(err)
			}
			before = []byte(`["Bash(zenify e2e *)"]`)
			if err := os.WriteFile(rec, before, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		dir := filepath.Dir(settingsPath(home))
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		_, err := EnsureKitPermissions(UserKitTarget(home), false)
		_ = os.Chmod(dir, 0o755)
		if err == nil {
			t.Fatalf("withPrev=%v: want settings write error", withPrev)
		}
		got, rerr := os.ReadFile(rec)
		if withPrev {
			if rerr != nil || string(got) != string(before) {
				t.Fatalf("record not restored: %q %v", got, rerr)
			}
		} else if !os.IsNotExist(rerr) {
			t.Fatalf("record should be absent, got %q %v", got, rerr)
		}
	}
}

func TestKitSandbox_UnionKeepsSandboxThenRemovesOnlyKit(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"sandbox":{"enabled":true,"excludedCommands":["git *"]}}`)
	added, err := EnsureKitSandbox(UserKitTarget(home), false)
	if err != nil || added != len(KitSandboxExcluded) {
		t.Fatalf("added=%d err=%v", added, err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	var doc struct {
		Sandbox struct {
			Enabled  bool     `json:"enabled"`
			Excluded []string `json:"excludedCommands"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	want := slices.Concat([]string{"git *"}, KitSandboxExcluded)
	if !doc.Sandbox.Enabled || !reflect.DeepEqual(doc.Sandbox.Excluded, want) {
		t.Fatalf("sandbox=%+v", doc.Sandbox)
	}
	if _, err := os.Stat(kitPermissionsRecord(home)); !os.IsNotExist(err) {
		t.Fatalf("sandbox ensure must not touch the allow record: %v", err)
	}
	removed, err := RemoveKitSandbox(UserKitTarget(home), false)
	if err != nil || removed != len(KitSandboxExcluded) {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	raw, _ = os.ReadFile(settingsPath(home))
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if want := []string{"git *"}; !reflect.DeepEqual(doc.Sandbox.Excluded, want) {
		t.Fatalf("after remove: %v", doc.Sandbox.Excluded)
	}
}

func TestKitSandbox_NonObjectSandboxSkips(t *testing.T) {
	home := t.TempDir()
	body := `{"sandbox":true}`
	writeSettings(t, home, body)
	if _, err := EnsureKitSandbox(UserKitTarget(home), false); err == nil {
		t.Fatal("expected error for non-object sandbox")
	}
	if raw, _ := os.ReadFile(settingsPath(home)); string(raw) != body {
		t.Fatalf("settings changed: %s", raw)
	}
}

func TestKitAllowRules_BrokerMCPServers(t *testing.T) {
	for _, want := range []string{"mcp__zenify-grafana__*", "mcp__zenify-posthog__*", "mcp__zenify-zenie__*"} {
		found := false
		for _, r := range KitAllowRules {
			found = found || r == want
		}
		if !found {
			t.Errorf("KitAllowRules lacks %q", want)
		}
	}
}

func TestKitAllowRules_FigmaReadOnly(t *testing.T) {
	const prefix = "mcp__zenify-figma__"
	tools := []string{"create_session", "get_design_context", "get_screenshot", "get_metadata",
		"get_variable_defs", "get_figjam", "get_code_connect_map", "get_code_connect_suggestions",
		"get_context_for_code_connect", "get_comments", "get_libraries", "search_design_system", "whoami"}
	for _, tool := range tools {
		if !slices.Contains(KitAllowRules, prefix+tool) {
			t.Errorf("KitAllowRules lacks %q", prefix+tool)
		}
	}
	n := 0
	for _, r := range KitAllowRules {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	if n != 13 {
		t.Errorf("figma rules = %d, want 13", n)
	}
	if slices.Contains(KitAllowRules, prefix+"*") {
		t.Error("figma has write tools; wildcard must not be allowed")
	}
}

func TestKitStackEntries(t *testing.T) {
	subs := []string{"init", "add", "checkout", "rebase", "push", "submit", "view"}
	for _, sub := range subs {
		if r := "Bash(gh stack " + sub + " *)"; !slices.Contains(KitAllowRules, r) {
			t.Errorf("KitAllowRules missing %s", r)
		}
		if r := "gh stack " + sub + " *"; !slices.Contains(KitSandboxExcluded, r) {
			t.Errorf("KitSandboxExcluded missing %s", r)
		}
	}
	if !slices.Contains(KitAllowRules, "Bash(gh stack --help)") {
		t.Error("KitAllowRules missing Bash(gh stack --help)")
	}
	for _, r := range slices.Concat(KitAllowRules, KitSandboxExcluded) {
		if r == "Bash(gh stack *)" || r == "gh stack *" {
			t.Errorf("blanket stack entry %q auto-allows every subcommand", r)
		}
	}
}

// The broker commands run without a prompt and outside the sandbox (they reach
// the broker and the DB); no blanket zenify entry is listed.
func TestKitBrokerEntries(t *testing.T) {
	for _, c := range []string{"zenify db-read *", "zenify redis-read *", "zenify data run *"} {
		if !slices.Contains(KitAllowRules, "Bash("+c+")") {
			t.Errorf("KitAllowRules missing Bash(%s)", c)
		}
		if !slices.Contains(KitSandboxExcluded, c) {
			t.Errorf("KitSandboxExcluded missing %s", c)
		}
	}
	for _, r := range slices.Concat(KitAllowRules, KitSandboxExcluded) {
		if r == "Bash(zenify *)" || r == "zenify *" {
			t.Errorf("blanket entry %q auto-allows every zenify command", r)
		}
	}
}

func TestKitAsk_UnionThenRemovesOnlyKit(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"permissions":{"allow":["Bash(ls *)"],"ask":["Bash(rm *)"]}}`)
	added, err := EnsureKitAsk(UserKitTarget(home), false)
	if err != nil || added != len(KitAskRules) {
		t.Fatalf("added=%d err=%v", added, err)
	}
	raw, _ := os.ReadFile(settingsPath(home))
	var doc struct {
		Permissions struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if want := slices.Concat([]string{"Bash(rm *)"}, KitAskRules); !reflect.DeepEqual(doc.Permissions.Ask, want) {
		t.Fatalf("ask=%v", doc.Permissions.Ask)
	}
	if want := []string{"Bash(ls *)"}; !reflect.DeepEqual(doc.Permissions.Allow, want) {
		t.Fatalf("ask ensure changed allow: %v", doc.Permissions.Allow)
	}
	removed, err := RemoveKitAsk(UserKitTarget(home), false)
	if err != nil || removed != len(KitAskRules) {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	raw, _ = os.ReadFile(settingsPath(home))
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Bash(rm *)"}; !reflect.DeepEqual(doc.Permissions.Ask, want) {
		t.Fatalf("after remove: %v", doc.Permissions.Ask)
	}
}

// Claude Code reads * in a Bash rule as any text; a prd write in either flag
// order (root flags too) must hit an ask rule, a stg write or prd dry-run none.
func TestKitAskRules_MatchProdWritesOnly(t *testing.T) {
	var res []*regexp.Regexp
	for _, r := range KitAskRules {
		if !strings.HasPrefix(r, "Bash(") {
			continue
		}
		body := strings.TrimSuffix(strings.TrimPrefix(r, "Bash("), ")")
		res = append(res, regexp.MustCompile("^"+strings.ReplaceAll(regexp.QuoteMeta(body), `\*`, ".*")+"$"))
	}
	hit := func(cmd string) bool {
		return slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(cmd) })
	}
	for _, c := range []string{
		"zenify data run --prd --write -- node /w/docs/scripts/x.js",
		"zenify data run --write --prd -- node /w/docs/scripts/x.js",
		"zenify data run --prd --lumi --write -- node x.js",
		"zenify --no-color data run --prd --write -- node x.js",
		"zenify data run --prd --write=true -- node x.js",
	} {
		if !hit(c) {
			t.Errorf("prd write %q prompts nothing", c)
		}
	}
	if !hit("ssh host 'docker compose down'") {
		t.Error("ssh prompts nothing")
	}
	for _, c := range []string{
		"zenify data run --stg --write -- node x.js",
		"zenify data run --prd -- node x.js --dry-run",
		"zenify db-read --prd collections",
		"zenify await data-write --summary x --command-file /out/data-write-cmd.txt",
	} {
		if hit(c) {
			t.Errorf("%q prompts, want no ask", c)
		}
	}
}

// zenie's item_move writes a Plane state; ask beats the mcp__zenify-zenie__*
// allow, so every call must prompt.
func TestKitAskRules_ZenieItemMove(t *testing.T) {
	if !slices.Contains(KitAskRules, "mcp__zenify-zenie__item_move") {
		t.Fatal("KitAskRules lacks mcp__zenify-zenie__item_move")
	}
}

var retiredMCPFixture = []string{
	"mcp__playwright__browser_navigate",
	"mcp__playwright__browser_snapshot",
	"mcp__playwright__browser_take_screenshot",
	"mcp__playwright__browser_click",
	"mcp__playwright__browser_type",
	"mcp__playwright__browser_evaluate",
	"mcp__playwright__browser_console_messages",
	"mcp__playwright__browser_wait_for",
	"mcp__playwright__browser_set_storage_state",
}

func TestKitAllowRulesNoPlaywrightMCP(t *testing.T) {
	found := false
	for _, r := range KitAllowRules {
		if strings.HasPrefix(r, "mcp__playwright__") {
			t.Fatalf("playwright MCP rule still present: %q", r)
		}
		if r == "Bash(zenify browser *)" {
			found = true
		}
	}
	if !found {
		t.Fatal("Bash(zenify browser *) missing")
	}
}

func TestKitSandboxExcludesBrowser(t *testing.T) {
	for _, r := range KitSandboxExcluded {
		if r == "zenify browser *" {
			return
		}
	}
	t.Fatal("zenify browser * missing from KitSandboxExcluded")
}

// seedRetired writes settings + record holding the 9 retired MCP rules, one
// kit rule and (in settings only) a user rule.
func seedRetired(t *testing.T, home string) {
	t.Helper()
	recorded := append(append([]string{}, retiredMCPFixture...), "Bash(zenify e2e *)")
	allow := append(append([]string{}, recorded...), "Bash(ls *)")
	aj, _ := json.Marshal(allow)
	writeSettings(t, home, `{"permissions":{"allow":`+string(aj)+`}}`)
	rj, _ := json.Marshal(recorded)
	if err := os.MkdirAll(filepath.Dir(kitPermissionsRecord(home)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kitPermissionsRecord(home), rj, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveRetiredKitPermissions(t *testing.T) {
	home := t.TempDir()
	seedRetired(t, home)
	n, err := RemoveRetiredKitPermissions(UserKitTarget(home), false)
	if err != nil || n != 9 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	want := []string{"Bash(zenify e2e *)", "Bash(ls *)"}
	if got := readAllow(t, home); !reflect.DeepEqual(got, want) {
		t.Fatalf("allow=%v", got)
	}
	raw, _ := os.ReadFile(kitPermissionsRecord(home))
	var rec []string
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rec, []string{"Bash(zenify e2e *)"}) {
		t.Fatalf("record=%v", rec)
	}
}

func TestRemoveKitPermissionsStillRemovesAll(t *testing.T) {
	home := t.TempDir()
	seedRetired(t, home)
	n, err := RemoveKitPermissions(UserKitTarget(home), false)
	if err != nil || n != 10 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := readAllow(t, home); !reflect.DeepEqual(got, []string{"Bash(ls *)"}) {
		t.Fatalf("allow=%v", got)
	}
	if _, err := os.Stat(kitPermissionsRecord(home)); !os.IsNotExist(err) {
		t.Fatalf("record should be gone: %v", err)
	}
}

func TestRemoveRetiredKitPermissionsNoRecord(t *testing.T) {
	home := t.TempDir()
	writeSettings(t, home, `{"permissions":{"allow":["Bash(ls *)"]}}`)
	n, err := RemoveRetiredKitPermissions(UserKitTarget(home), false)
	if n != 0 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

// Plane MCP tools mix reads and writes behind one `action` parameter, so a
// server-wide allow rule would auto-approve writes; plane-guard decides instead.
func TestKitAllowRules_NoPlaneWildcard(t *testing.T) {
	for _, r := range KitAllowRules {
		if strings.HasPrefix(r, "mcp__zenify-plane") {
			t.Errorf("KitAllowRules must not allow %q", r)
		}
	}
}

// `zenify figma status|record` writes ~/.zenify/cache/figma, which the Bash
// sandbox denies, so it is both pre-allowed and sandbox-excluded.
func TestKitFigmaCacheEntries(t *testing.T) {
	if !slices.Contains(KitAllowRules, "Bash(zenify figma *)") {
		t.Error("KitAllowRules missing Bash(zenify figma *)")
	}
	if !slices.Contains(KitSandboxExcluded, "zenify figma *") {
		t.Error("KitSandboxExcluded missing zenify figma *")
	}
}
