// internal/apply/permissions.go
package apply

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// KitAllowRules are the tool rules the kit unions into permissions.allow of
// ~/.claude/settings.json so Playwright UI-verify, `zenify e2e|visual`, the
// broker commands `zenify db-read|redis-read|data run` and the broker MCPs run
// without permission prompts. `zenify browser *` is a wildcard: the wrapper
// refuses every subcommand outside its allowlist (run-code, upload, drop,
// attach, show, …), so the wrapper, not this prompt, is the guard.
//
// zenify-grafana, zenify-posthog and zenify-zenie DO get server-wide
// wildcards: every tool is read-only on the far side (mcp-grafana runs
// --disable-write with a Viewer service-account token; PostHog gets
// x-posthog-read-only; zenie's MCP endpoint offers read tools only, except the
// write tools listed in KitAskRules (item_move) and the two review tools, which
// act only on the caller's own PRs), so the far side, not this prompt, is the
// write guard. The zenify- prefix is
// reserved for kit-registered servers, but the rule matches by name only: a
// user's own server registered under one of these names is auto-approved too.
//
// `zenify figma *` (status|record) only reads and writes the local Figma node
// cache under ~/.zenify/cache/figma and never touches the network, so it is
// pre-allowed. `record --from` only accepts a regular, non-symlink file under
// the temp directory whose content matches the part.
//
// zenify-figma does NOT get a wildcard: the official Figma MCP has write tools
// (use_figma, upload_assets, send_code_to_figma, generate_*, create_new_file, ...),
// so only the read tools are listed and writes keep prompting. create_session
// only opens a session (required before any file tool) and modifies no file.
var KitAllowRules = []string{
	"Bash(zenify e2e *)",
	"Bash(zenify visual *)",
	"Bash(zenify ui-verify *)",
	"Bash(zenify browser *)",
	"Bash(zenify db-read *)",
	"Bash(zenify redis-read *)",
	"Bash(zenify data run *)",
	"Bash(gh stack --help)",
	"Bash(gh stack init *)",
	"Bash(gh stack add *)",
	"Bash(gh stack checkout *)",
	"Bash(gh stack rebase *)",
	"Bash(gh stack push *)",
	"Bash(gh stack submit *)",
	"Bash(gh stack view *)",
	"mcp__zenify-grafana__*",
	"mcp__zenify-posthog__*",
	"mcp__zenify-zenie__*",
	"mcp__zenify-figma__create_session",
	"mcp__zenify-figma__get_design_context",
	"mcp__zenify-figma__get_screenshot",
	"mcp__zenify-figma__get_metadata",
	"mcp__zenify-figma__get_variable_defs",
	"mcp__zenify-figma__get_figjam",
	"mcp__zenify-figma__get_code_connect_map",
	"mcp__zenify-figma__get_code_connect_suggestions",
	"mcp__zenify-figma__get_context_for_code_connect",
	"mcp__zenify-figma__get_comments",
	"mcp__zenify-figma__get_libraries",
	"mcp__zenify-figma__search_design_system",
	"mcp__zenify-figma__whoami",
	"Bash(zenify figma *)",
}

// KitSandboxExcluded are the commands the kit unions into
// sandbox.excludedCommands: `zenify e2e login` writes ~/.zenify and reaches the
// local web app, both of which the Bash sandbox denies, so without this the
// verifier would have to ask for the sandbox to be disabled. Only login: other
// e2e subcommands run repo journey code and stay sandboxed. The `gh stack`
// subcommands the skills run read gh auth and call GitHub, both denied by the
// sandbox; only those are listed, so a new or dangerous subcommand still asks
// and stays sandboxed, and git-guard blocks merge/unstack/link/alias before any
// permission rule. `zenify db-read` / `redis-read` / `data run` reach the
// broker, and `data run`'s child dials the DB directly; the child is still
// checked by git-guard, and prd writes stay gated by the broker role and the
// dry-run key. `zenify figma *` writes the node cache ~/.zenify/cache/figma,
// which the sandbox denies. `zenify browser *` is listed because the playwright-cli daemon
// writes ~/.zenify/playwright and reaches the local dev app. Inert when the
// sandbox is off.
var KitSandboxExcluded = []string{
	"zenify e2e login *",
	"zenify browser *",
	"zenify db-read *",
	"zenify redis-read *",
	"zenify data run *",
	"gh stack init *",
	"gh stack add *",
	"gh stack checkout *",
	"gh stack rebase *",
	"gh stack push *",
	"gh stack submit *",
	"gh stack view *",
	"zenify figma *",
}

// KitAskRules are the rules the kit unions into permissions.ask: a production
// write through `zenify data run` prompts even in bypassPermissions mode,
// since an ask rule beats the allow rule above. That turns "wait for the user's
// ok before --prd --write" into a real prompt; stg writes stay unprompted. Both
// flag orders are listed, and the leading * also covers root flags. ssh asks
// too: a command on a remote host is outside git-guard and cannot be undone.
// zenie's item_move writes a work item's state, so it asks first: ask beats the
// mcp__zenify-zenie__* allow.
var KitAskRules = []string{
	"Bash(zenify *data run*--prd*--write*)",
	"Bash(zenify *data run*--write*--prd*)",
	"Bash(ssh *)",
	"mcp__zenify-zenie__item_move",
}

// KitDenyRule is the rule the kit unions into permissions.deny of
// ~/.claude/settings.json so an agent does not read the workspace credential
// file by accident (FR-10). It lives in user settings because Claude Code loads
// a project's .claude/settings.json only from the session's own directory, not
// from a parent workspace. "//" anchors the path at the filesystem root; a
// single "/" in user settings would resolve under ~/.claude/.
func KitDenyRule(workspace string) (string, error) {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	return denyRuleFor(abs, runtime.GOOS), nil
}

// denyRuleFor builds the rule for an absolute path. On Windows Claude Code
// matches paths in POSIX form (C:\Users\a becomes /c/Users/a), so the drive
// letter is lowercased, its colon dropped and backslashes turned into "/".
func denyRuleFor(abs, goos string) string {
	p := abs
	if goos == "windows" {
		p = strings.ReplaceAll(p, `\`, "/")
		if len(p) >= 2 && p[1] == ':' {
			p = "/" + strings.ToLower(p[:1]) + p[2:]
		}
	}
	return "Read(/" + p + "/.zenify/.env)"
}

// kitList is one settings array of ~/.claude/settings.json the kit unions
// entries into, with the record under ~/.zenify of what it added so removal
// never touches an entry the user already had.
type kitList struct {
	outer, inner string
	rules        []string
	settings     func(root string) string
	record       func(root string) string
}

var (
	allowList   = kitList{outer: "permissions", inner: "allow", rules: KitAllowRules, settings: claudeSettings, record: kitPermissionsRecord}
	sandboxList = kitList{outer: "sandbox", inner: "excludedCommands", rules: KitSandboxExcluded, settings: claudeSettings, record: kitSandboxRecord}
	askList     = kitList{outer: "permissions", inner: "ask", rules: KitAskRules, settings: claudeSettings, record: kitAskRecord}
	denyList    = kitList{outer: "permissions", inner: "deny", settings: claudeSettings, record: kitDenyRecord}
)

func claudeSettings(root string) string {
	return filepath.Join(root, ".claude", "settings.json")
}

func kitDenyRecord(home string) string {
	return filepath.Join(home, ".zenify", "kit-deny.json")
}

func kitAskRecord(home string) string {
	return filepath.Join(home, ".zenify", "kit-ask.json")
}

func kitPermissionsRecord(home string) string {
	return filepath.Join(home, ".zenify", "playwright", "kit-permissions.json")
}

func kitSandboxRecord(home string) string {
	return filepath.Join(home, ".zenify", "playwright", "kit-sandbox.json")
}

// listOf decodes root[l.outer] one level and its l.inner array. A non-object
// outer or non-array inner is an error (caller leaves the file alone).
func (l kitList) listOf(root map[string]json.RawMessage) (map[string]json.RawMessage, []string, error) {
	obj := map[string]json.RawMessage{}
	if raw, ok := root[l.outer]; ok {
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return nil, nil, fmt.Errorf("settings.json %q is not an object, skipping %s", l.outer, l.outer)
		}
	}
	var list []string
	if raw, ok := obj[l.inner]; ok {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, nil, fmt.Errorf("settings.json \"%s.%s\" is not a string array, skipping %s", l.outer, l.inner, l.outer)
		}
	}
	return obj, list, nil
}

func (l kitList) write(path string, root, obj map[string]json.RawMessage, list []string, mode os.FileMode) error {
	if root == nil {
		root = map[string]json.RawMessage{}
	}
	if list == nil {
		list = []string{}
	}
	a, err := json.Marshal(list)
	if err != nil {
		return err
	}
	obj[l.inner] = a
	p, err := marshalNoEscape(obj)
	if err != nil {
		return err
	}
	root[l.outer] = json.RawMessage(p)
	out, err := marshalNoEscape(root)
	if err != nil {
		return err
	}
	return writeAtomic(path, out, mode)
}

func (l kitList) readRecord(home string) ([]string, error) {
	raw, err := os.ReadFile(l.record(home)) //nolint:gosec // G304 -- fixed path under the caller's home dir
	if err != nil {
		return nil, err
	}
	var rules []string
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil, fmt.Errorf("%s record malformed: %w", filepath.Base(l.record(home)), err)
	}
	return rules, nil
}

// EnsureKitPermissions unions KitAllowRules into permissions.allow, keeping
// existing entries and order, and records the rules it added. Returns the
// number added; nothing is written when it is 0 or dryRun.
func EnsureKitPermissions(t KitTarget, dryRun bool) (int, error) {
	return t.allow().ensure("", dryRun)
}

// EnsureKitSandbox unions KitSandboxExcluded into sandbox.excludedCommands,
// with the same record and user-removal rules as EnsureKitPermissions.
func EnsureKitSandbox(t KitTarget, dryRun bool) (int, error) {
	return t.sandbox().ensure("", dryRun)
}

// EnsureKitAsk unions KitAskRules into permissions.ask, with the same record
// and user-removal rules as EnsureKitPermissions.
func EnsureKitAsk(t KitTarget, dryRun bool) (int, error) {
	return t.ask().ensure("", dryRun)
}

// RemoveKitAsk removes only the ask rules the kit recorded adding.
func RemoveKitAsk(t KitTarget, dryRun bool) (int, error) {
	return t.ask().remove("", dryRun)
}

// RemoveKitPermissions removes only the rules the kit recorded adding.
// Without a record it removes nothing and returns an error.
func RemoveKitPermissions(t KitTarget, dryRun bool) (int, error) {
	return t.allow().remove("", dryRun)
}

// RetiredKitAllowRules are the Playwright MCP rules earlier kits added; they
// are no longer in KitAllowRules and `zenify up` removes them.
var RetiredKitAllowRules = []string{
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

// RemoveRetiredKitPermissions removes only RetiredKitAllowRules the kit
// recorded adding. A machine with no record has nothing to remove: (0, nil).
func RemoveRetiredKitPermissions(t KitTarget, dryRun bool) (int, error) {
	if _, err := os.Stat(t.permissionsRecord); os.IsNotExist(err) {
		return 0, nil
	}
	return t.allow().removeRules("", RetiredKitAllowRules, dryRun)
}

// RemoveKitSandbox removes only the excluded commands the kit recorded adding.
func RemoveKitSandbox(t KitTarget, dryRun bool) (int, error) {
	return t.sandbox().remove("", dryRun)
}

// EnsureKitDeny unions KitDenyRule(workspace) into permissions.deny of
// <home>/.claude/settings.json, recording it in <home>/.zenify/kit-deny.json
// next to the rules of other workspaces (same user-removal rule as the allow
// list).
func EnsureKitDeny(home, workspace string, dryRun bool) (int, error) {
	rule, err := KitDenyRule(workspace)
	if err != nil {
		return 0, err
	}
	return denyList.ensureRules(home, []string{rule}, dryRun)
}

// RemoveKitDeny removes this workspace's deny rule, only when the kit recorded
// adding it; other workspaces' recorded rules stay in settings and record.
func RemoveKitDeny(home, workspace string, dryRun bool) (int, error) {
	rule, err := KitDenyRule(workspace)
	if err != nil {
		return 0, err
	}
	return denyList.removeRules(home, []string{rule}, dryRun)
}

func (l kitList) ensure(home string, dryRun bool) (int, error) {
	return l.ensureRules(home, l.rules, dryRun)
}

func (l kitList) remove(home string, dryRun bool) (int, error) {
	return l.removeRules(home, nil, dryRun)
}

func (l kitList) ensureRules(home string, rules []string, dryRun bool) (int, error) {
	path := l.settings(home)
	root, mode, err := readSettingsRoot(path)
	if err != nil {
		return 0, err
	}
	if root == nil {
		root = map[string]json.RawMessage{}
	}
	obj, list, err := l.listOf(root)
	if err != nil {
		return 0, err
	}
	have := map[string]bool{}
	for _, a := range list {
		have[a] = true
	}
	prev, err := l.readRecord(home)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	// An entry already in the record but absent from the list was removed by
	// the user on purpose: never re-add it.
	recorded := map[string]bool{}
	for _, r := range prev {
		recorded[r] = true
	}
	var added []string
	for _, r := range rules {
		if !have[r] && !recorded[r] {
			added = append(added, r)
		}
	}
	if len(added) == 0 || dryRun {
		return len(added), nil
	}
	// Record first so a settings change is never unrecorded (the kit could
	// never remove it). If the settings write then fails, restore the previous
	// record: a leftover record would make the next run treat every new entry
	// as user-removed and never add it.
	seen := map[string]bool{}
	var rec []string
	for _, r := range append(prev, added...) {
		if !seen[r] {
			seen[r] = true
			rec = append(rec, r)
		}
	}
	recJSON, err := json.Marshal(rec)
	if err != nil {
		return 0, err
	}
	if err := writeAtomic(l.record(home), recJSON, 0o644); err != nil {
		return 0, err
	}
	if err := l.write(path, root, obj, append(list, added...), mode); err != nil {
		if prev == nil {
			_ = os.Remove(l.record(home))
		} else if pj, merr := json.Marshal(prev); merr == nil {
			_ = writeAtomic(l.record(home), pj, 0o644)
		}
		return 0, err
	}
	return len(added), nil
}

// removeRules removes the recorded entries named in only (every recorded entry
// when only is nil) and drops them from the record; the record file goes when
// nothing is left in it.
func (l kitList) removeRules(home string, only []string, dryRun bool) (int, error) {
	rec, err := l.readRecord(home)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, fmt.Errorf("no %s record: %w", strings.TrimSuffix(filepath.Base(l.record(home)), ".json"), err)
		}
		return 0, err
	}
	path := l.settings(home)
	root, mode, err := readSettingsRoot(path)
	if err != nil {
		return 0, err
	}
	if root == nil {
		return 0, nil
	}
	obj, list, err := l.listOf(root)
	if err != nil {
		return 0, err
	}
	want := map[string]bool{}
	for _, r := range only {
		want[r] = true
	}
	drop := map[string]bool{}
	var keep []string
	for _, r := range rec {
		if only == nil || want[r] {
			drop[r] = true
		} else {
			keep = append(keep, r)
		}
	}
	kept := []string{}
	removed := 0
	for _, a := range list {
		if drop[a] {
			removed++
			continue
		}
		kept = append(kept, a)
	}
	if dryRun {
		return removed, nil
	}
	if removed > 0 {
		if err := l.write(path, root, obj, kept, mode); err != nil {
			return 0, err
		}
	}
	if len(keep) == 0 {
		_ = os.Remove(l.record(home))
		return removed, nil
	}
	kj, err := json.Marshal(keep)
	if err != nil {
		return removed, err
	}
	return removed, writeAtomic(l.record(home), kj, 0o644)
}
