// internal/cli/hookactions.go
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/api"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/brokerclient"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitstate"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/observe"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/plugin"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/trackstats"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/wt"
)

const znfDisciplineSentinel = "znf-discipline-local"

// runDocsSyncHook drives docsSyncCore for the docs-sync hook id. Sync notes
// go to stderr (matching the `docs sync` subcommand); stdout always gets the
// hook's required "{}" so Claude Code's hook-output parser is satisfied.
// Fail-open: any error from the core is logged, never surfaced as a failure.
func runDocsSyncHook(wsRoot string, w io.Writer) int {
	defer failOpen(w, nil)
	if err := docsSyncCore(wsRoot, os.Stderr); err != nil {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf docs-sync: %v", err))
	}
	fmt.Fprintln(w, "{}")
	return 0
}

// runObserveHook calls the already-extracted observe cores directly. count's
// stdout MUST be w (not io.Discard) — the soft-cap warning IS the hook's
// output; discarding it would silently drop the entire feature. Neither core
// gets a trailing "{}" appended here: they own their own stdout contract
// (each emits an advice-JSON only when it has something to say), and both
// self-recover from panic internally, so this wrapper only routes.
func runObserveHook(wsRoot, kind string, w io.Writer) int {
	switch kind {
	case "count":
		return runObserveCount(os.Stdin, w, os.Getenv, observe.Bump)
	case "meter":
		return runObserveMeter(os.Stdin, w, observe.Record)
	}
	return 0
}

// runSessionStart is the Go body of the SessionStart hook (it runs as a global
// hook, so no $CLAUDE_PLUGIN_ROOT is available; the materialized skill path is
// used directly). Order matters: docs-sync first so the store is current, then
// ensureWorkspace so freshly pulled rules land in .claude/rules — the harness
// has already loaded this session's settings/rules by the time SessionStart
// fires, so the writes take effect from the next session; the CREATE/UPDATE
// lines forwarded to stdout are what tell the CURRENT session its on-disk
// rules are newer than what it loaded. Then the BOOTSTRAP digest for machines
// without the discipline sentinel.
func runSessionStart(wsRoot string, w io.Writer) int {
	defer failOpen(w, nil)
	if err := docsSyncCore(wsRoot, os.Stderr); err != nil {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf docs-sync: %v", err))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		_ = ensureWorkspace(wsRoot, home, w, os.Stderr, ensureOpts{})
	}
	// One line, only when a newer release exists; before the digest so the
	// digest's early return cannot swallow it.
	updateNudge(w)
	brokerRoleLine(w)
	autonomousLine(w)
	featuresLine(wsRoot, w)
	if !sentinelPresent() {
		digest := readBootstrapDigest()
		if digest != "" {
			fmt.Fprint(w, digest)
			return 0
		}
	}
	return 0
}

// brokerRoleLine tells a session up front what the broker allows: the dev prd
// limits (so the agent does not try refused reads) and, for any cached role,
// the `zenify data run` entry point. It reads only the token cache (no
// network, expiry ignored) and prints nothing without one. The JWT is never
// printed.
func brokerRoleLine(w io.Writer) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	_, login, role, ok := brokerclient.CachedIdentity(home)
	if !ok {
		return
	}
	suffix := ""
	if role == api.RoleAgent {
		fmt.Fprintf(w, "broker: login=%s role=agent — prd: read only; ghi prd cần lead, dừng bằng zenify await data-write\n", login) //znf:allow-lang
	}
	if role == api.RoleDev {
		fmt.Fprintf(w, "broker: login=%s role=dev — prd: %s; cần dữ liệu prd thì dùng stg hoặc nhờ lead\n", login, api.DevPrdSummary()) //znf:allow-lang
		suffix = "; prd: cần lead"                                                                                                      //znf:allow-lang
	}
	fmt.Fprintf(w, `data: agent tự chạy zenify data run --stg|--prd [--write] -- <lệnh> (dry-run trước; --prd --write chờ "ok" của người dùng; xem _shared/data-scripts.md)%s`+"\n", suffix) //znf:allow-lang
}

// autonomousLine points an unattended worker (ZNF_AUTONOMOUS=1, exactly "1")
// at the shared doc that overrides every human gate; otherwise it prints nothing.
func autonomousLine(w io.Writer) {
	if os.Getenv("ZNF_AUTONOMOUS") != "1" {
		return
	}
	fmt.Fprintf(w, "autonomous: ZNF_AUTONOMOUS=1 — read %s first; it overrides every human gate in znf skills\n", znfSkillFile("_shared", "autonomous.md"))
}

// featuresLine announces enabled overlay feature toggles. A read error goes to
// stderr and prints nothing on w; the hook never fails because of it.
func featuresLine(wsRoot string, w io.Writer) {
	if wsRoot == "" {
		return
	}
	feats, err := manifest.ReadFeatures(filepath.Join(wsRoot, ".zenify-overlay.yaml"))
	if err != nil {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf features: %v", err))
		return
	}
	if feats["github.issues"] {
		fmt.Fprintln(w, "features: github.issues on — znf:ship links a GitHub issue (Closes #N) before opening a PR")
	}
	if feats["infra"] {
		infraLine(w)
	}
	if feats["track"] {
		fmt.Fprintf(w, "features: track on — read %s first: cook/fix/hotfix/ship/ci-watch record to zenify track, and znf:ship watches CI after opening a PR (as --watch); next task / backlog → zenify track stats --brief first (track.md#Backlog); plan today → track.md#Daily plan\n", znfSkillFile("_shared", "track.md"))
		now := time.Now()
		if trackOnboardLine(wsRoot, w) {
			if err := runCloseDay(w, os.Stderr, wsRoot, now, false); err != nil {
				ui.New(os.Stderr).Note("track close-day: " + err.Error())
			}
		}
		trackSummaryLine(wsRoot, w, now)
	}
}

// sessionInfraEnvApps lists the env Application names for the infra line; a
// seam so tests need no kubectl.
var sessionInfraEnvApps = func(ctx context.Context) ([]string, error) {
	return infra.EnvApps(ctx, infra.ExecRunner())
}

// infraLine announces the devbox env workflow. It prints nothing without a
// devbox state; a state read error goes to stderr. A kubectl failure still
// prints the line with "? env" and notes the error on stderr.
func infraLine(w io.Writer) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf infra line: home dir: %v", err))
		return
	}
	st, err := infra.LoadState(home)
	if err != nil {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf infra line: %v", err))
		return
	}
	if st == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	envs := "? env"
	apps, err := sessionInfraEnvApps(ctx)
	if err != nil {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf infra line: list envs: %v", err))
	} else {
		slugs := infra.EnvSlugs(apps)
		envs = fmt.Sprintf("%d env", len(slugs))
		if len(slugs) > 0 {
			envs += " (" + strings.Join(slugs, ", ") + ")"
		}
	}
	fmt.Fprintf(w, "features: infra on — devbox %s, %s; znf:run deploys to https://web-<slug>.%s\n", st.Domain, envs, st.Domain)
}

// trackOnboardLine reminds the dev to onboard when log.md has no `onboard` row. A missing log.md means not onboarded; any other read error goes to stderr
// and prints nothing on w. It reports whether the ledger is onboarded.
func trackOnboardLine(wsRoot string, w io.Writer) bool {
	raw, err := os.ReadFile(filepath.Join(wsRoot, ".zenify", "track", "log.md")) //nolint:gosec // G304 -- path under the workspace root, not user input
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf track onboard check: %v", err))
		return false
	}
	ev, malformed := trackstats.ParseLog(string(raw))
	if malformed > 0 {
		ui.New(os.Stderr).Note(fmt.Sprintf("track: log.md has %d malformed lines", malformed))
	}
	for _, e := range ev {
		if e.Type == "onboard" {
			return true
		}
	}
	fmt.Fprintf(w, "track: not onboarded — run the Onboard section of %s\n", znfSkillFile("_shared", "track.md"))
	return false
}

// trackSummaryLine prints one line of open work so the agent starts the session knowing it.
// It reads local files only (localTrackInput) and never calls gh, so a
// session start stays fast; PR counts are as fresh as the last stats run. Read errors go to
// stderr and print nothing on w; a line with nothing open is not printed.
func trackSummaryLine(wsRoot string, w io.Writer, now time.Time) {
	dir := filepath.Join(wsRoot, ".zenify", "track")
	note := func(err error) { ui.New(os.Stderr).Note(fmt.Sprintf("znf track summary: %v", err)) }
	in, err := localTrackInput(dir, wsRoot, now)
	if errors.Is(err, errNoTrackLog) {
		return
	}
	if err != nil {
		note(err)
		return
	}
	res, _ := trackstats.Compute(in)
	var parts []string
	if n := len(res.Kitchen.Carried); n > 0 {
		parts = append(parts, fmt.Sprintf("%d carried", n))
	}
	if p := res.Today.DailyPlan; p != nil {
		done, total := 0, 0
		for _, it := range p.Items {
			switch it.Status {
			case "done":
				done++
				total++
			case "cancelled":
			default:
				total++
			}
		}
		parts = append(parts, fmt.Sprintf("plan %d/%d done", done, total))
	}
	if n := res.Today.PRsWaiting; n > 0 {
		parts = append(parts, fmt.Sprintf("%d PR waiting", n))
	}
	if n := len(res.Backlog.Items); n > 0 {
		parts = append(parts, fmt.Sprintf("%d backlog", n))
	}
	if len(parts) > 0 {
		fmt.Fprintln(w, "track: "+strings.Join(parts, " · "))
	}
}

// errNoTrackLog reports a workspace whose ledger has no log.md yet.
var errNoTrackLog = errors.New("no track log.md")

// localTrackInput builds a stats Input from the track files alone: log.md, sessions/*.log,
// live beats, merged.json, pr-status.json and the backlog cache. It never calls gh. A missing
// log.md returns errNoTrackLog.
func localTrackInput(dir, wsRoot string, now time.Time) (trackstats.Input, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "log.md")) //nolint:gosec // G304 -- path under the workspace root, not user input
	if errors.Is(err, os.ErrNotExist) {
		return trackstats.Input{}, errNoTrackLog
	}
	if err != nil {
		return trackstats.Input{}, err
	}
	in := trackstats.Input{Log: string(raw), Today: now.Format("2006-01-02"), Now: now, Workspace: wsRoot}
	// Sessions and beats tell a stale item a live tab still holds from one left behind (backlog).
	if in.Beats, err = readBeats(dir); err != nil {
		return trackstats.Input{}, err
	}
	if in.Sessions, err = readSessionLogs(dir); err != nil {
		return trackstats.Input{}, err
	}
	if in.Cache, err = readMergedCache(dir); err != nil {
		return trackstats.Input{}, err
	}
	in.PRStatusCache = map[string]trackstats.PRStatus{}
	if b, err := os.ReadFile(filepath.Join(dir, "pr-status.json")); err == nil { //nolint:gosec // G304 -- path under the workspace root
		if err := json.Unmarshal(b, &in.PRStatusCache); err != nil {
			return trackstats.Input{}, fmt.Errorf("parse pr-status.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return trackstats.Input{}, err
	}
	c, err := readBacklogCache(filepath.Join(dir, backlogCache))
	if err != nil {
		return trackstats.Input{}, err
	}
	if c != nil {
		issues, plane := c.Issues, c.Plane
		in.GitHub = func() ([]trackstats.Issue, error) { return issues, nil }
		in.Plane = func() ([]trackstats.PlaneItem, error) { return plane, nil }
		in.SDD = c.SDD
	}
	return in, nil
}

func sentinelPresent() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "CLAUDE.md")) //nolint:gosec // G304 -- path is ~/.claude/CLAUDE.md, computed from home, not user input
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), znfDisciplineSentinel)
}

// znfSkillFile is the absolute path of a file under the kit plugin's skills/
// dir in the marketplace (<zenifyHome>/plugin-marketplace/plugins/znf).
func znfSkillFile(rel ...string) string {
	return filepath.Join(append([]string{plugin.PluginDir(zenifyHome(os.Getenv, os.UserHomeDir)), "skills"}, rel...)...)
}

func readBootstrapDigest() string {
	p := znfSkillFile("using-zenify-kit", "BOOTSTRAP.txt")
	raw, err := os.ReadFile(p) //nolint:gosec // G304 -- p is a fixed path under the zenify home, not user input
	if err != nil {
		return ""
	}
	return string(raw)
}

// runGitStateHook prints the repo-state report for the workspace (FR-6).
// Session mode: plain text — Claude Code adds SessionStart stdout to context.
// Stop mode: Claude Code does NOT surface plain Stop stdout, so the standing
// alarm travels as {"systemMessage": ...}; a clean workspace prints "{}".
// Scope base is $CLAUDE_PROJECT_DIR when set (the directory the session was
// opened in), else wsRoot; deploy tiers stop at wsRoot's own .claude/deploy-branches
// (stopAt is inclusive — nothing above wsRoot is read).
func runGitStateHook(wsRoot string, mode gitstate.Mode, w io.Writer) int {
	var wrote bool
	defer failOpen(w, &wrote)
	base := os.Getenv("CLAUDE_PROJECT_DIR")
	if base == "" {
		base = wsRoot
	}
	report := gitstate.Run(base, wsRoot, mode)
	// Built into a string and written once at the end (rather than at each
	// early return) so failOpen can tell, via wrote, whether a panic during
	// gitstate.Run left the hook's contract unfulfilled.
	var out string
	switch {
	case mode == gitstate.Stop && report == "":
		out = "{}\n"
	case mode == gitstate.Stop:
		b, _ := json.Marshal(map[string]string{"systemMessage": report})
		out = string(b) + "\n"
	case report == "":
		// Session mode, nothing to report: SessionStart stdout is injected
		// verbatim as context, so a literal "{}" would land in the model's
		// context as noise — print nothing instead.
	default:
		out = report
	}
	wrote = true
	if out != "" {
		fmt.Fprint(w, out)
	}
	return 0
}

// failOpen guarantees the hook never crashes the user's session: a panic is
// recovered and swallowed so dispatchHook's caller still sees exit 0. wrote
// tracks whether the caller had already written its output before the panic;
// when non-nil and still false, a bare "{}" is emitted so a hook whose
// contract requires JSON (e.g. the Stop hook) never comes back empty. Pass
// nil to opt out — used by callers whose contract has no such requirement.
func failOpen(w io.Writer, wrote *bool) {
	if r := recover(); r != nil {
		ui.New(os.Stderr).Note(fmt.Sprintf("znf hook recovered: %v", r))
		if wrote != nil && !*wrote {
			fmt.Fprintln(w, "{}")
		}
	}
}

// runWtReportHook prints ONE line naming the merged worktrees and stale state
// entries `wt sweep --all` would remove across the workspace — or nothing.
// Read-only and bounded: no fetch, no lsof, each git call capped at 5s, and a
// repo that errors is dropped from the tally rather than failing the hook.
// SessionStart stdout is injected verbatim as context, so silence (not "{}")
// is the empty case, matching runGitStateHook. failOpen is pointed at
// io.Discard here (not w): on a panic before wrote flips true, "{}" is
// swallowed there instead of reaching w, so this hook never prints "{}".
func runWtReportHook(wsRoot string, w io.Writer) int {
	var wrote bool
	defer failOpen(io.Discard, &wrote) // never emit "{}" on this hook
	r := gitx.TimeoutRunner(5 * time.Second)
	var counts []wt.RepoCount
	for _, repo := range wt.WorkspaceRepos(wsRoot) {
		c, err := wt.CountSweepable(r, repo)
		if err != nil {
			continue
		}
		counts = append(counts, c)
	}
	if line := wt.FormatReport(counts); line != "" {
		fmt.Fprintln(w, line)
	}
	wrote = true
	return 0
}
