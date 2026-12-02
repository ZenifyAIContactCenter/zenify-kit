package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/apply"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/devenv"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/docsview"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ghx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/lock"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/managed"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/mcpreg"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/playwright"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/reconcile"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/tui"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui/applyview"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/version"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// buildPlan runs the read-only reconciler core: auth → list → scan → classify.
// Injected runners make it unit-testable without gh/git. sources is the Where
// step's answer (nil when it did not run) — merged with the legacy flat-layout
// guess (flatSources), an explicit source winning over the guess.
func buildPlan(m *manifest.Manifest, gh ghx.Runner, git gitx.Runner, workspace string, sources map[string]reconcile.Source) ([]reconcile.RepoPlan, ghx.Auth, error) {
	auth, err := ghx.CheckAuth(gh)
	if err != nil {
		return nil, auth, err
	}
	if !auth.LoggedIn {
		return nil, auth, nil // let the caller emit the friendly gh-auth-login message
	}
	remote, err := ghx.ListRepos(gh, m.Org)
	if err != nil {
		return nil, auth, err
	}
	access := map[string]ghx.RemoteRepo{}
	for _, r := range remote {
		if r.HasAccess() {
			access[r.Name] = r
		}
	}
	scans := map[string]gitx.RepoState{}
	for _, r := range m.Repos {
		st, err := gitx.Scan(git, filepath.Join(workspace, r.Path))
		if err != nil {
			return nil, auth, err
		}
		scans[r.Name] = st
	}
	merged := flatSources(m, git, workspace)
	for k, v := range sources {
		merged[k] = v // an explicit Where answer wins over the flat-layout guess
	}
	merged = dropInPlaceSources(m, workspace, merged)
	plans := reconcile.Build(m, access, scans, merged)
	return orderRelocateFirst(plans), auth, nil
}

// orderRelocateFirst moves RELOCATE plans ahead of everything else so a
// destination is never taken by a clone before the move lands (FR-4.4).
// Stable: relative order inside each half is preserved.
func orderRelocateFirst(plans []reconcile.RepoPlan) []reconcile.RepoPlan {
	out := make([]reconcile.RepoPlan, 0, len(plans))
	for _, p := range plans {
		if p.State == reconcile.Relocate {
			out = append(out, p)
		}
	}
	for _, p := range plans {
		if p.State != reconcile.Relocate {
			out = append(out, p)
		}
	}
	return out
}

// planData is the JSON payload for `up --json`.
type planData struct {
	Account  string               `json:"account"`
	LoggedIn bool                 `json:"logged_in"`
	Repos    []reconcile.RepoPlan `json:"repos"`
}

func renderPlanJSON(w io.Writer, plans []reconcile.RepoPlan, auth ghx.Auth) error {
	return writeJSON(w, planData{Account: auth.Account, LoggedIn: auth.LoggedIn, Repos: plans})
}

func renderPlanTable(w io.Writer, plans []reconcile.RepoPlan, auth ghx.Auth) {
	u := ui.New(w)
	u.KV([][2]string{{"Account", auth.Account}})
	u.Blank()
	rows := make([][]string, 0, len(plans))
	for _, p := range plans {
		rows = append(rows, []string{p.Name, string(p.State), p.Reason})
	}
	u.Table([]string{"REPO", "STATE", "REASON"}, rows)
	u.Blank()
	_, _ = fmt.Fprintln(w, "(dry-run — nothing was changed; run with --apply or in a terminal to apply)")
}

// minVersionFloor is the binary version that introduced the apply path. A
// binary older than this refuses to mutate (FR-004). A "dev" build is never
// blocked (see version.MeetsMin). Written v-prefixed; goreleaser injects
// {{.Version}} WITHOUT the prefix ("0.17.2") and MeetsMin normalises both. Set to the
// current public floor so the gate is real (a pre-0.3.0 binary is blocked) yet
// can never self-block: any release carrying apply is >= v0.3.0.
const minVersionFloor = "v0.3.0"

// docsRemote is the knowledge-store repo `zenify up --apply` clones on a
// brand-new machine when the store is absent. The on-disk store is named
// "docs" (M6a; see defaultDocsRepo in docs.go), but the GitHub repo itself
// is still named zenify-knowledge — that split is intentional, not a
// mismatch to "fix".
const docsRemote = "git@github.com:ZenifyAIContactCenter/zenify-knowledge.git"

// ensureDocsStore clones the docs knowledge store to its resolved path
// (resolveDocsStore) when absent, then reconciles the workspace view
// (docsview.EnsureView) against it. Onboarding convenience: FAIL-OPEN. A
// clone failure or a view failure only warns — it must never abort `up
// --apply`, which is why this returns nothing.
func ensureDocsStore(w io.Writer, errW io.Writer, git gitx.Runner, workspace string) {
	store := resolveDocsStore(workspace, os.Getenv, os.UserHomeDir, os.Stat, os.ReadDir)
	if fi, err := os.Stat(filepath.Join(store, ".git")); err != nil || !fi.IsDir() {
		// gitx.Runner always runs `git -C <dir> ...`, and `git -C` fails
		// immediately if <dir> does not exist yet. On a genuinely fresh
		// machine (no prior ~/.zenify at all) filepath.Dir(store) is
		// ~/.zenify, which nothing else creates — so the parent must be
		// created before the clone can run. Failure here is itself
		// fail-open: git.Run below will just fail (and warn) the same way
		// it would for any other clone error.
		if err := os.MkdirAll(filepath.Dir(store), 0o750); err != nil {
			_, _ = fmt.Fprintf(errW, "warning: docs store parent dir: %v (onboarding otherwise succeeded)\n", err)
		}
		sp := ui.NewSpinner(errW, "Cloning docs knowledge store")
		sp.Start()
		if _, err := git.Run(filepath.Dir(store), "clone", docsRemote, store); err != nil {
			sp.Fail(fmt.Sprintf("docs store clone: %v (onboarding otherwise succeeded)", err))
		} else {
			sp.Success("Cloned docs knowledge store")
		}
	}
	viewDir := filepath.Join(workspace, defaultDocsRepo)
	if viewDir != store { // not migrated yet when equal — store IS the workspace docs dir, nothing to link
		for _, n := range docsview.EnsureView(docsview.OSFS{}, store, viewDir) {
			_, _ = fmt.Fprintln(w, n)
		}
	}
	for _, n := range ensureLocalDirs(viewDir) {
		_, _ = fmt.Fprintln(w, n)
	}
}

// runApply executes the actionable plans under the full b2a safety sequence:
// version gate → workspace lock → pre-mutation snapshot → apply → persist the
// ownership manifest. The lock is released on return.
func runApply(w io.Writer, errW io.Writer, plans []reconcile.RepoPlan, m *manifest.Manifest, src, workspace string, gh ghx.Runner, git gitx.Runner) error {
	return runApplyWith(w, errW, plans, m, src, workspace, gh, git, false)
}

// runApplyWith is runApply with --non-interactive threaded through: when set, no step may
// launch an interactive child process even from a terminal.
func runApplyWith(w io.Writer, errW io.Writer, plans []reconcile.RepoPlan, m *manifest.Manifest, src, workspace string, gh ghx.Runner, git gitx.Runner, nonInteractive bool) error {
	if err := version.GuardMutation(version.Current(), minVersionFloor); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	// Claude/Codex trust, local MCP lookups and the kit records are keyed by
	// the canonical workspace; the wizard and --workspace pass what the user typed.
	workspace = canonicalPath(workspace)

	zenifyDir := filepath.Join(workspace, ".zenify")
	if err := os.MkdirAll(zenifyDir, 0o750); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}

	host, _ := os.Hostname()
	h, err := lock.Acquire(zenifyDir, os.Getpid(), host, applyNow())
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return exitcode.New(exitcode.LockHeld, err)
		}
		return exitcode.New(exitcode.Fail, err)
	}
	defer func() { _ = h.Release() }()

	// Load (or start) the ownership manifest, then write a pre-mutation snapshot
	// of the files this run touches (FR-022 capture half; a future `zenify
	// backups restore`, FR-052, is the consumer). This whole-run snapshot stays a
	// manual-restore-only backup: nothing here auto-restores from it on failure.
	// FR-9a has since wired per-repo auto-restore-on-failure (stage → verify →
	// restore inside apply.Apply), but it operates on a SEPARATE per-repo
	// "txn-<name>" snapshot (see apply.go), not on the whole-run snapshot taken
	// here — so item #2 below (scope restore to the failed repo's paths) is DONE
	// there, not a TODO. Every action here is create-if-absent (settings
	// skeleton, clone) or append-if-absent (exclude), so a partial run is safe to
	// re-run and there is nothing destructive to roll back.
	//
	// RELOCATE moves are logged to <snapshot>/relocate.json (writeRelocateLog);
	// the whole-run snapshot itself only holds files.
	//
	// The snapshot id is unique per run — the unix second plus the pid — so even
	// two runs within one second never overwrite an earlier capture.
	manifestPath := filepath.Join(zenifyDir, "manifest.json")
	owned, err := managed.Load(manifestPath)
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	snapshotID := fmt.Sprintf("apply-%d-%d", applyNow(), os.Getpid())
	if _, err := managed.Snapshot(snapshotID, snapshotTargets(plans, workspace), filepath.Join(zenifyDir, "snapshots")); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	writeRelocateLog(filepath.Join(zenifyDir, "snapshots", snapshotID), workspace, plans, errW)

	repoByName := map[string]manifest.Repo{}
	for _, r := range m.Repos {
		repoByName[r.Name] = r
	}

	// live drives the animated applyview only on a real styled TTY; off-TTY
	// (pipe/NO_COLOR/tests) keeps the static Step lines below, byte-clean.
	uApply := ui.New(w)
	live := uApply.Styled()

	var prog *tea.Program
	var progDone chan struct{}
	if live {
		model := applyview.New(len(plans))
		prog = tea.NewProgram(model, tea.WithOutput(w))
		progDone = make(chan struct{})
		go func() { _, _ = prog.Run(); close(progDone) }()
	}

	opts := apply.Options{
		Workspace: workspace, Org: m.Org, Owned: owned, RepoByName: repoByName,
		SnapshotRoot: filepath.Join(zenifyDir, "snapshots"),
		ManifestPath: manifestPath,
		Now:          applyNow,
	}
	if live {
		opts.OnProgress = func(done, total int, repo string, state reconcile.State, failed bool) {
			prog.Send(applyview.ProgressMsg{Done: done, Total: total, Repo: repo, State: state, Failed: failed})
		}
	}
	results, err := apply.Apply(plans, opts, gh, git)

	if live {
		prog.Send(applyview.DoneMsg{})
		<-progDone
	}
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}

	var failed int
	if !live {
		for _, r := range results {
			label := fmt.Sprintf("%s (%s)", r.Repo, r.State)
			if r.Err != nil {
				failed++
				detail := fmt.Sprintf("ERROR: %v", r.Err)
				if r.Action != "" {
					detail = fmt.Sprintf("%s — ERROR: %v", r.Action, r.Err)
				}
				uApply.Step(ui.StatusFail, label, detail)
				continue
			}
			uApply.Step(ui.StatusOK, label, r.Action)
		}
	} else {
		for _, r := range results {
			if r.Err != nil {
				failed++
			}
		}
	}

	migrateEnv(w, errW, plans, m, src, workspace, owned)

	if err := owned.Save(manifestPath); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	if err := writeWorkspacePointer(os.Getenv, os.UserHomeDir, workspace); err != nil {
		_, _ = fmt.Fprintln(errW, "warning: could not record workspace pointer:", err)
	}

	// Provision playwright-cli (frontend workspaces only), retire the kit's
	// Playwright MCP and its allow rules (every workspace). NON-FATAL: a failure
	// warns but does not fail onboarding or the failed-count return.
	if home, herr := os.UserHomeDir(); herr != nil || home == "" {
		_, _ = fmt.Fprintf(errW, "warning: playwright bootstrap: cannot resolve home: %v\n", herr)
	} else {
		playwrightProvision(w, errW, hasFrontendRepo(m), codexOnPath(), playwright.Options{
			Runner: func(name string, args []string) error { // stream: the chromium download is otherwise a silent multi-minute wait
				c := exec.Command(name, args...) //nolint:gosec // G204 -- fixed trusted binary, args are internally-computed subcommands, not attacker-controlled shell input
				c.Stdout, c.Stderr = w, errW
				return c.Run()
			},
			Output: func(name string, args []string) ([]byte, error) { // bounded like runClaudeBounded; stdout only, the parser reads it
				ctx, cancel := context.WithTimeout(context.Background(), claudeMCPTimeout)
				defer cancel()
				c := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204 -- fixed trusted binary, internally-computed args
				c.WaitDelay = 2 * time.Second
				return c.Output()
			},
			Home:   home,
			Getenv: os.Getenv,
			GOOS:   runtime.GOOS,
			Stdout: w,
		})
	}

	// gh-stack extension for stacked PRs (FR-6.1). NON-FATAL.
	ensureGHStack(gh, w, errW)

	// Onboarding convenience (Task 5): clone the docs knowledge store on a
	// brand-new machine when it's absent, then reconcile the workspace view.
	// FAIL-OPEN — never affects `failed` or the return below.
	ensureDocsStore(w, errW, git, workspace)

	// Hooks + model pin + store config distribution, all fail-open (W0 FR-01.4);
	// never affects `failed`.
	var localErrs []string
	keep := userKeep{Removals: true}
	home, herr := os.UserHomeDir()
	if herr == nil && home != "" {
		rep := ensureWorkspace(workspace, home, w, errW, ensureOpts{ForceLocal: true})
		renderCodexSummary(rep, w)
		localErrs = rep.LocalErrs
		// A user Codex copy goes only when the workspace got its own.
		keep.CodexHooks = !rep.CodexInstalled || userCodexIsWorkspace(codexHomeDir(home, os.Getenv), workspace)
		fi, lerr := os.Lstat(rep.CodexLinkPath)
		keep.SkillsLink = lerr != nil || fi.Mode()&os.ModeSymlink == 0
	}
	run := pluginRunner(workspace) // runClaudeIn(workspace) outside tests
	if err := installPluginLocal(workspace, zenifyHome(os.Getenv, os.UserHomeDir), run); err != nil {
		_, _ = fmt.Fprintln(errW, "warning: znf plugin:", err)
		localErrs = append(localErrs, "plugin install: "+err.Error())
	} else {
		// The plugin is current now, so ensure's earlier resync failure is moot.
		kept := localErrs[:0]
		for _, e := range localErrs {
			if !strings.HasPrefix(e, "plugin: ") {
				kept = append(kept, e)
			}
		}
		localErrs = kept
	}
	// FR-2.4: local MCP headersHelper runs only in a trusted workspace.
	if herr == nil && home != "" {
		if _, err := apply.EnsureClaudeTrust(apply.ClaudeJSON(home), workspace, false); err != nil {
			_, _ = fmt.Fprintln(errW, "warning: claude trust:", err)
			localErrs = append(localErrs, "claude trust: "+err.Error())
		}
	}
	// Broker-backed Grafana/PostHog/Zenie MCP servers for Claude (FR-9). The broker
	// comes from the trusted (embedded) manifest, never --manifest or cwd: the
	// registered headersHelper `zenify broker headers` resolves it the same
	// way, so the MCP URL and its token always name one broker.
	bm, _ := brokerManifest("", "")
	localMCPs, err := registerBrokerMCP(w, errW, workspace, bm, run)
	if err != nil {
		localErrs = append(localErrs, "broker MCP: "+err.Error())
	}
	// Figma's remote MCP: OAuth per developer, no broker; warn-only, never a local failure.
	registerFigmaMCP(w, errW, run)
	// Per-developer Plane MCP (stdio, the dev's own PAT, not via the broker).
	// Its plane-guard hook is a workspace hook: after a failed local step those
	// are unwired below, so Plane waits for the next up rather than run unguarded.
	if len(localErrs) == 0 {
		patSet := func() bool { return planePATSet(os.Getenv, workspace) }
		if bm != nil && bm.Plane != nil {
			patSet = planePATSetFor(w, workspace, bm.Plane.URL,
				npmTokenInteractive(nonInteractive, term.IsTerminal(int(os.Stdin.Fd())), term.IsTerminal(int(os.Stdout.Fd()))), defaultPlaneTokenDeps())
		}
		plane, err := registerPlaneMCP(w, errW, workspace, bm, patSet, run)
		if err != nil {
			localErrs = append(localErrs, "plane MCP: "+err.Error())
		}
		localMCPs = append(localMCPs, plane...)
		// The kit's user zenify-plane stays when no local one was registered,
		// and it runs on the dev's PAT: its plane-guard is a user hook, so the
		// user install stays whole until the local Plane is registered.
		// A registration error is already a local error with its own cause.
		if len(plane) == 0 && err == nil && bm != nil && bm.Plane != nil && herr == nil && home != "" {
			if owned, err := mcpreg.KitOwned(filepath.Join(home, ".claude.json"), "", "zenify-plane"); err == nil && owned {
				localErrs = append(localErrs, "plane MCP: chưa đăng ký được zenify-plane local nên giữ bản cấp user cùng plane-guard; thiếu PLANE_API_KEY thì chạy lại zenify up --apply trong terminal để dán Plane token, thiếu uv thì cài uv") //znf:allow-lang
			}
		}
	}
	// FR-5.5: the user-level install goes only once every local step succeeded.
	var migrateErr error
	switch {
	case len(localErrs) > 0:
		migrateErr = fmt.Errorf("giữ nguyên bản cài cấp user vì bước local lỗi: %s", strings.Join(localErrs, "; ")) //znf:allow-lang
		_, _ = fmt.Fprintln(errW, migrateErr)
		if herr == nil && home != "" {
			unwireLocalHooks(home, codexHomeDir(home, os.Getenv), workspace, errW)
		}
	case herr == nil && home != "":
		removed, err := migrateUserInstalls(home, codexHomeDir(home, os.Getenv), userScoped(localMCPs), keep, run, false)
		for _, r := range removed {
			_, _ = fmt.Fprintln(w, "đã gỡ bản cài cấp user:", r) //znf:allow-lang
		}
		if err != nil {
			migrateErr = fmt.Errorf("gỡ bản cài cấp user: %w", err) //znf:allow-lang
			_, _ = fmt.Fprintln(errW, migrateErr)
			// A migration that stopped part-way leaves some user hooks behind.
			unwireLocalHooks(home, codexHomeDir(home, os.Getenv), workspace, errW)
		}
	}

	// NPM_TOKEN for repos installing from GitHub Packages (FR-6). FAIL-OPEN.
	if dirs, err := repoDirsFor(workspace); err != nil {
		fmt.Fprintf(errW, "warning: npm token: %v\n", err)
	} else {
		interactive := npmTokenInteractive(nonInteractive, term.IsTerminal(int(os.Stdin.Fd())), term.IsTerminal(int(os.Stdout.Fd())))
		refresh := npmRefresh(os.Stdout)
		if err := ensureNPMToken(w, dirs, gh, interactive, refresh); err != nil {
			fmt.Fprintf(errW, "warning: %v\n", err)
		}
	}

	// wt / pm shims so skills and headless workers can call them. FAIL-OPEN.
	if home, err := os.UserHomeDir(); err != nil || home == "" {
		fmt.Fprintf(errW, "warning: shims: cannot resolve home: %v\n", err)
	} else {
		written, skipped, serr := apply.InstallShims(home, false)
		if serr != nil {
			fmt.Fprintf(errW, "warning: shims: %v\n", serr)
		}
		for _, p := range written {
			fmt.Fprintf(w, "shim: wrote %s\n", p)
		}
		for _, p := range skipped {
			fmt.Fprintf(errW, "warning: %s exists and is not managed by zenify; left unchanged\n", p)
		}
	}

	if failed > 0 {
		return exitcode.New(exitcode.Fail, fmt.Errorf("apply: %d repo(s) failed", failed))
	}
	if migrateErr != nil {
		return exitcode.New(exitcode.Fail, migrateErr)
	}
	return nil
}

// settingsEnvPaths lists the settings.local.json files whose "env" block may
// hold credentials: the workspace's, each repo's, and each repo worktree's copy
// (<repo>/.worktrees/*/.claude/settings.local.json). Worktree copies are
// best-effort: one that does not load is left out and returned in skipped, so
// it never blocks the rest; a broken workspace or repo file still aborts.
func settingsEnvPaths(workspace string, repoPaths []string) (paths, skipped []string) {
	paths = []string{filepath.Join(workspace, ".claude", "settings.local.json")}
	for _, rp := range repoPaths {
		paths = append(paths, filepath.Join(workspace, rp, ".claude", "settings.local.json"))
		wts, _ := filepath.Glob(filepath.Join(workspace, rp, ".worktrees", "*", ".claude", "settings.local.json"))
		for _, wt := range wts {
			if apply.CheckSettingsFile(wt) != nil {
				skipped = append(skipped, wt)
				continue
			}
			paths = append(paths, wt)
		}
	}
	return paths, skipped
}

// envMigrationKeys drops the env keys the kit itself writes into
// settings.local.json (FR-8.2): those must stay there, never move to .zenify/.env.
func envMigrationKeys(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n != apply.SubagentModelEnv && n != apply.ReviewerEnv {
			out = append(out, n)
		}
	}
	return out
}

// migrateEnv moves manifest keys out of the workspace, repo and repo worktree
// settings.local.json env blocks into <workspace>/.zenify/.env (FR-9), then
// denies agent reads of that file in ~/.claude/settings.json (FR-10). It runs under the apply lock and
// before the ownership manifest is saved, so re-recorded fingerprints persist.
// Fail-open; prints key names only, never a value.
func migrateEnv(w, errW io.Writer, plans []reconcile.RepoPlan, m *manifest.Manifest, src, workspace string, owned *managed.Manifest) {
	var repoPaths []string
	for _, p := range plans {
		repoPaths = append(repoPaths, p.Path)
	}
	paths, skipped := settingsEnvPaths(workspace, repoPaths)
	for _, p := range skipped {
		_, _ = fmt.Fprintf(w, "env: bỏ qua %s — file settings của worktree không đọc được, xử lý tay\n", p) //znf:allow-lang
	}
	if !migrateSettingsAndMerge(w, errW, paths, envMigrationKeys(manifest.KeyNames(m.AllKeys())), devenv.Path(workspace), owned) {
		_, _ = fmt.Fprintln(errW, "env: bỏ qua dựng lại .zenify/.env do bước chuyển key lỗi") //znf:allow-lang
	} else if err := renderEnvStep(w, m, src, devenv.Path(workspace), owned, false); err != nil {
		_, _ = fmt.Fprintf(errW, "env: không dựng được .zenify/.env (%v)\n", err) //znf:allow-lang
	}
	home, herr := os.UserHomeDir()
	if herr != nil || home == "" {
		_, _ = fmt.Fprintf(errW, "permissions: không thêm được luật deny .zenify/.env (home: %v)\n", herr) //znf:allow-lang
		return
	}
	if n, err := apply.EnsureKitDeny(home, workspace, false); err != nil {
		_, _ = fmt.Fprintf(errW, "permissions: không thêm được luật deny .zenify/.env (%v)\n", err) //znf:allow-lang
	} else if n > 0 {
		rule, _ := apply.KitDenyRule(workspace)
		_, _ = fmt.Fprintf(w, "permissions: chặn agent đọc .zenify/.env (%s trong ~/.claude/settings.json)\n", rule) //znf:allow-lang
	}
}

// migrateSettingsAndMerge moves manifest and legacy MYSQL_* keys out of the
// settings files into envPath (FR-9), then joins the legacy keys there into
// MYSQL_URL (FR-12.3). Prints key names only, never a value.
// It reports false when the settings migration failed.
func migrateSettingsAndMerge(w, errW io.Writer, paths, manifestKeys []string, envPath string, owned *managed.Manifest) bool {
	res, err := apply.MigrateSettingsEnv(paths, apply.MigrationKeys(manifestKeys), envPath, owned)
	if err != nil {
		_, _ = fmt.Fprintf(errW, "env: không chuyển được key sang .zenify/.env (%v)\n", err) //znf:allow-lang
	}
	if len(res.Moved) > 0 {
		_, _ = fmt.Fprintf(w, "env: chuyển %d key (%s)\n", len(res.Moved), strings.Join(res.Moved, ", ")) //znf:allow-lang
	}
	if len(res.Removed) > 0 {
		_, _ = fmt.Fprintf(w, "env: xoá %d placeholder rỗng (%s)\n", len(res.Removed), strings.Join(res.Removed, ", ")) //znf:allow-lang
	}
	for _, k := range res.Conflicts {
		_, _ = fmt.Fprintf(w, "env: bỏ qua %s — hai giá trị khác nhau, xử lý tay\n", k) //znf:allow-lang
	}
	for _, k := range res.Skipped {
		_, _ = fmt.Fprintf(w, "env: bỏ qua %s — giá trị không phải chuỗi một dòng, xử lý tay\n", k) //znf:allow-lang
	}
	if err != nil {
		return false // which keys conflict is unknown; merging could drop a value settings still holds
	}
	mergeMySQLURLStep(w, errW, envPath, append(append([]string{}, res.Conflicts...), res.Skipped...))
	return true
}

// renderEnvStep rebuilds envPath as the grouped scaffold of the manifest keys.
// src is where m came from (loadKitManifest). A recorded key the manifest lacks
// is deleted only when envDeletionGate allows it; otherwise it stays in the
// file and in owned.EnvKeys. dryRun only prints what would change; otherwise
// it saves the file and records the kit-managed key names in owned.EnvKeys —
// new names and the EnvKeysVersion stamp only from the embedded manifest.
// Prints key names only, never a value.
func renderEnvStep(w io.Writer, m *manifest.Manifest, src, envPath string, owned *managed.Manifest, dryRun bool) error {
	old, err := devenv.Load(envPath)
	if err != nil {
		return err
	}
	current := manifest.KeyNames(m.AllKeys())
	prev := owned.EnvKeys
	allowed, reason := envDeletionGate(src, version.Current(), owned.EnvKeysVersion)
	var held []string
	if !allowed {
		skip := map[string]bool{}
		for _, k := range current {
			skip[k] = true
		}
		for _, k := range owned.EnvKeys {
			if _, ok := old.Get(k); ok && !skip[k] {
				skip[k] = true
				held = append(held, k)
			}
		}
		prev = nil
	}
	res := devenv.Render(old, m.PlacedKeys(), prev)
	if !dryRun {
		if err := res.File.Save(envPath); err != nil {
			return err
		}
		if src == "embedded" {
			owned.EnvKeys = append(current, held...)
			if bumpEnvKeysVersion(version.Current(), owned.EnvKeysVersion) {
				owned.EnvKeysVersion = version.Current()
			}
		} else {
			// only the embedded manifest may add a key: one recorded from
			// a checkout would be deleted by the next embedded run
			was := map[string]bool{}
			for _, k := range owned.EnvKeys {
				was[k] = true
			}
			var kept []string
			for _, k := range current {
				if was[k] {
					kept = append(kept, k)
				}
			}
			owned.EnvKeys = append(kept, held...)
		}
	}
	for _, l := range []struct {
		label string
		names []string
	}{{"thêm", res.Added}, {"xoá", res.Removed}} { //znf:allow-lang
		if len(l.names) > 0 {
			_, _ = fmt.Fprintf(w, "env: %s %s\n", l.label, strings.Join(l.names, ", "))
		}
	}
	if len(held) > 0 {
		_, _ = fmt.Fprintf(w, "env: giữ %s — %s\n", strings.Join(held, ", "), reason) //znf:allow-lang
	}
	if len(res.Undescribed) > 0 {
		_, _ = fmt.Fprintf(w, "env: custom thiếu mô tả %s\n", strings.Join(res.Undescribed, ", ")) //znf:allow-lang
	}
	if len(res.Shadowed) > 0 {
		_, _ = fmt.Fprintf(w, "env: giữ giá trị trùng của %s dưới dạng comment\n", strings.Join(res.Shadowed, ", ")) //znf:allow-lang
	}
	return nil
}

// envDeletionGate reports whether renderEnvStep may delete a recorded key the
// manifest lacks: only with the manifest embedded in this binary, and only
// when this binary is not older than the one that last recorded EnvKeys
// (recorded). When it may not, reason says why, for the keep line.
func envDeletionGate(src, current, recorded string) (bool, string) {
	if src != "embedded" {
		return false, fmt.Sprintf("manifest không phải bản nhúng (%s)", src) //znf:allow-lang
	}
	if !envVersionNotOlder(current, recorded) {
		return false, "binary cũ hơn bản đã ghi" //znf:allow-lang
	}
	return true, ""
}

// envVersionNotOlder reports current >= recorded. A dev build is comparable
// only to another dev build; an empty or unparsable version is unsure, and
// unsure is "older".
func envVersionNotOlder(current, recorded string) bool {
	if current == "dev" || recorded == "dev" {
		return current == recorded
	}
	ok, err := version.MeetsMin(current, recorded)
	return err == nil && ok
}

// bumpEnvKeysVersion reports whether a write by current re-stamps
// EnvKeysVersion: when nothing is recorded, when current is not older, or
// when the stamp is a dev or unparsable one and current is a release. A
// release stamp is never replaced by an older or a dev one.
func bumpEnvKeysVersion(current, recorded string) bool {
	if recorded == "" || envVersionNotOlder(current, recorded) {
		return true
	}
	if _, err := version.MeetsMin(current, "v0.0.0"); err != nil || current == "dev" {
		return false
	}
	_, err := version.MeetsMin("v0.0.0", recorded)
	return err != nil || recorded == "dev"
}

// mergeMySQLURLStep joins the legacy MYSQL_* keys of .zenify/.env into
// MYSQL_URL (FR-12.3). held names keys the settings migration left in a
// settings file; a legacy key among them blocks the merge, since deleting it
// from .zenify/.env would leave only the conflicting settings value. Prints
// key names only, never a value.
func mergeMySQLURLStep(w, errW io.Writer, envPath string, held []string) {
	for _, k := range held {
		for _, l := range apply.LegacyMySQLKeys {
			if k == l {
				_, _ = fmt.Fprintln(w, "env: bỏ qua MYSQL_URL — MYSQL_* còn xung đột trong settings, xử lý tay") //znf:allow-lang
				return
			}
		}
	}
	res, err := apply.MergeMySQLURL(envPath)
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(errW, "env: không ghép được MYSQL_* thành MYSQL_URL (%v)\n", err) //znf:allow-lang
	case res.Merged:
		_, _ = fmt.Fprintln(w, "env: ghép MYSQL_HOST, MYSQL_PORT, MYSQL_USER, MYSQL_PASSWORD, MYSQL_DATABASE thành MYSQL_URL") //znf:allow-lang
	case res.Dropped:
		_, _ = fmt.Fprintln(w, "env: xoá MYSQL_* cũ, MYSQL_URL đã có cùng giá trị") //znf:allow-lang
	case res.Conflict:
		_, _ = fmt.Fprintln(w, "env: bỏ qua MYSQL_URL — khác giá trị ghép từ MYSQL_*, xử lý tay") //znf:allow-lang
	case res.Invalid:
		_, _ = fmt.Fprintln(w, "env: bỏ qua MYSQL_URL — MYSQL_* không ghép được thành URL hợp lệ, xử lý tay") //znf:allow-lang
	case len(res.Missing) > 0:
		_, _ = fmt.Fprintf(w, "env: chưa ghép MYSQL_URL — thiếu %s, xử lý tay\n", strings.Join(res.Missing, ", ")) //znf:allow-lang
	}
}

// renderCodexSummary prints the Codex block of `zenify up` (FR-7.2).
func renderCodexSummary(rep ensureReport, w io.Writer) {
	if !rep.CodexInstalled {
		fmt.Fprintln(w, "Codex: không cài, bỏ qua") //znf:allow-lang
		return
	}
	fmt.Fprintln(w, "Codex:")
	fmt.Fprintf(w, "  skills: symlink %s\n", rep.CodexLinkPath)
	fmt.Fprintf(w, "  hooks: %d entry\n", rep.CodexHooks.Total())
	if rep.CodexHooks.Added+rep.CodexHooks.Updated > 0 {
		fmt.Fprintln(w, "    hook mới/đổi chưa chạy cho tới khi trust: mở codex, gõ /hooks, chọn trust") //znf:allow-lang
	}
	fmt.Fprintf(w, "  agents: %d\n", rep.CodexAgents)
}

// playwrightProvision is the seam runApplyWith reaches provisionPlaywright
// through; TestMain swaps it so no test shells out to the real claude/codex.
var playwrightProvision = provisionPlaywright

// provisionPlaywright installs the pinned playwright-cli when the workspace has
// a frontend repo, then (for every workspace) removes the kit-owned Playwright
// MCP registration for Claude and, when codex is on PATH, Codex, and drops the
// retired kit allow rules. NON-FATAL: every failure only warns.
func provisionPlaywright(w, errW io.Writer, frontend, codex bool, po playwright.Options) {
	if frontend {
		if err := playwright.Install(po); err != nil {
			_, _ = fmt.Fprintf(errW, "warning: playwright bootstrap: %v (onboarding otherwise succeeded)\n", err)
		}
	}
	targets := []playwright.Target{playwright.TargetClaude}
	if codex {
		targets = append(targets, playwright.TargetCodex)
	}
	for _, t := range targets {
		o := po
		o.Target = t
		state, err := playwright.Deregister(o)
		switch {
		case err != nil:
			_, _ = fmt.Fprintf(errW, "warning: playwright MCP removal (%s): %v\n", t, err)
		case state == playwright.RegCustom:
			_, _ = fmt.Fprintf(w, "playwright: giữ đăng ký MCP \"playwright\" bạn tự cấu hình (%s); znf:ui-verifier giờ dùng zenify browser\n", t) //znf:allow-lang
		case state == playwright.RegDesired || state == playwright.RegLegacyDefault:
			_, _ = fmt.Fprintf(w, "playwright: đã gỡ MCP \"playwright\" của kit (%s)\n", t) //znf:allow-lang
		}
	}
	if _, err := apply.RemoveRetiredKitPermissions(apply.UserKitTarget(po.Home), false); err != nil {
		_, _ = fmt.Fprintf(errW, "warning: playwright permissions: %v\n", err)
	}
}

// hasFrontendRepo reports whether the manifest onboards any frontend repo,
// gating Playwright provisioning (FR-014) to FE workspaces.
func hasFrontendRepo(m *manifest.Manifest) bool {
	for _, r := range m.Repos {
		for _, t := range r.Tags {
			if t == "frontend" {
				return true
			}
		}
	}
	return false
}

// snapshotTargets lists the files an apply run touches, so Snapshot can capture
// their pre-mutation state for recovery. It lists settings.local.json and the
// exclude file per actionable repo; Snapshot skips any that do not yet exist,
// so a freshly created skeleton or a fresh clone contributes nothing to capture.
func snapshotTargets(plans []reconcile.RepoPlan, workspace string) []string {
	var files []string
	for _, p := range plans {
		switch p.State {
		case reconcile.Clone, reconcile.Wire, reconcile.Adopt:
			repoDir := filepath.Join(workspace, p.Path)
			files = append(files,
				filepath.Join(repoDir, ".claude", "settings.local.json"),
				filepath.Join(repoDir, ".git", "info", "exclude"),
			)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		files = append(files, filepath.Join(home, ".claude", "settings.json"))
	}
	return files
}

// writeRelocateLog records every planned move next to the run's snapshot, so
// a hand rollback knows what was moved where (FR-4.4). To is the workspace-
// absolute destination (workspace joined with the manifest-relative Path),
// not the manifest-relative path alone, so the log is directly usable for a
// rollback without re-resolving it against the workspace root. Fail-open.
func writeRelocateLog(snapDir, workspace string, plans []reconcile.RepoPlan, errW io.Writer) {
	type mv struct{ From, To string }
	var moves []mv
	for _, p := range plans {
		if p.State == reconcile.Relocate {
			moves = append(moves, mv{From: p.From, To: filepath.Join(workspace, p.Path)})
		}
	}
	if len(moves) == 0 {
		return
	}
	b, _ := json.MarshalIndent(moves, "", "  ")
	if err := os.WriteFile(filepath.Join(snapDir, "relocate.json"), b, 0o600); err != nil {
		_, _ = fmt.Fprintln(errW, "warning: relocate log:", err)
	}
}

// applyNow returns the current unix time for the lock's diagnostic sidecar.
// Isolated so the value is injected in one place (tests do not call runApply's
// clock directly; the sidecar time is not asserted).
func applyNow() int64 { return time.Now().Unix() }

// dryRunApplyConflict rejects `--apply --dry-run` (i.e. --dry-run=true) together:
// --apply mutates and --dry-run (FR-050) is the non-mutating preview, so
// combining them is a contradiction. dryRunChanged is cmd.Flags().Changed(
// "dry-run") — true only when the user set --dry-run explicitly; dryRun is its
// value. The conflict needs all three: an explicit --dry-run set to true,
// alongside --apply. So the default (dry-run true, not set, no --apply) and the
// coherent `--apply --dry-run=false` (explicitly asking to mutate) both pass.
func dryRunApplyConflict(apply, dryRunChanged, dryRun bool) error {
	if apply && dryRunChanged && dryRun {
		return fmt.Errorf("cannot combine --apply with --dry-run: --apply mutates, --dry-run only previews")
	}
	return nil
}

func newUpCmd() *cobra.Command {
	var (
		jsonOut        bool
		nonInteractive bool
		dryRun         bool
		workspace      string
		manifestPath   string
		overlayPath    string
		applyFlag      bool
		reviewer       string
	)
	cmd := &cobra.Command{
		Use:   "up",
		Short: "Onboard workspace: wizard tương tác trong terminal, còn không thì in kế hoạch dry-run (--apply để chạy headless)", //znf:allow-lang
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := dryRunApplyConflict(applyFlag, cmd.Flags().Changed("dry-run"), dryRun); err != nil {
				return exitcode.New(exitcode.BadArgs, err)
			}
			if reviewer != "" && reviewer != "agent" && reviewer != "codex" && reviewer != "project" && reviewer != "agent+project" {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("--reviewer %q: want agent, codex, project or agent+project", reviewer))
			}
			cwd, _ := os.Getwd()
			isTTY := term.IsTerminal(int(os.Stdout.Fd()))
			wantWizard := decideMode(isTTY, applyFlag, cmd.Flags().Changed("dry-run"), dryRun, jsonOut, nonInteractive) == modeWizard
			var sources map[string]reconcile.Source
			ws, src, ok := resolveWorkspace(cwd, workspace, os.Getenv, os.UserHomeDir)
			var sourcesDir string
			if !ok && !wantWizard {
				return exitcode.New(exitcode.BadArgs, errors.New("chưa có workspace: dùng --workspace <dir> hoặc chạy zenify up có terminal")) //znf:allow-lang
			}
			if whereNeeded(wantWizard, src, ok) {
				home, _ := os.UserHomeDir()
				existing := ""
				if ok {
					existing = ws // pointer target (FR-3.2/SC-2)
				}
				res, werr := tui.RunWhere(tui.WhereConfig{
					Cwd:       cwd,
					Existing:  existing,
					OSDefault: osDefaultWorkspace(runtime.GOOS, home),
					Validate:  func(d string) error { return validateWorkspaceDir(expandHome(d, home), home, gitToplevel) },
				})
				if werr != nil {
					if tui.IsAborted(werr) {
						return exitcode.New(exitcode.Cancelled, werr)
					}
					return exitcode.New(exitcode.BadArgs, werr)
				}
				res.Workspace = expandHome(res.Workspace, home)
				res.SourcesDir = expandHome(res.SourcesDir, home)
				if err := os.MkdirAll(res.Workspace, 0o750); err != nil {
					return exitcode.New(exitcode.Fail, err)
				}
				ws = res.Workspace
				sourcesDir = res.SourcesDir
			}
			workspace = ws
			if reviewer != "" {
				settings := apply.WorkspaceLocalSettings(workspace)
				var rerr error
				if home, herr := os.UserHomeDir(); applyFlag && herr == nil {
					// An explicit choice must survive the one-time default migration: the
					// write and the record happen under the migration's lock.
					_, rerr = apply.SetReviewerExplicit(settings, apply.KitReviewerDefaultRecord(home), reviewer)
				} else {
					rerr = apply.SetReviewerEnv(settings, reviewer, !applyFlag)
				}
				if rerr != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "znf up: reviewer:", rerr)
				}
			}
			if overlayPath == "" {
				overlayPath = filepath.Join(workspace, ".zenify-overlay.yaml")
			}
			w := cmd.OutOrStdout()
			// A preview invocation (anything short of --apply) must show the
			// HOOKS / DOCS-STORE synthetic rows even when the manifest fails
			// to load or buildPlan errors below — both rows are derived from
			// home dir + workspace only (manifest/gh-independent), so there
			// is no reason to gate them behind a successful repo-plan build
			// (SC-10 dry-run parity).
			isPreview := !applyFlag
			m, mSrc, err := loadKitManifest(manifestPath, overlayPath)
			if err != nil {
				if isPreview {
					printPlanFooterRows(w, workspace)
				}
				return exitcode.New(exitcode.Fail, err)
			}
			if sourcesDir != "" {
				sources = scanSources(m, gitx.ExecRunner(), sourcesDir)
			}
			sp := ui.NewSpinner(cmd.ErrOrStderr(), "Đang dựng kế hoạch onboarding") //znf:allow-lang
			sp.Start()
			plans, auth, err := buildPlan(m, ghRunner, gitx.ExecRunner(), workspace, sources)
			if err != nil {
				sp.Fail("Dựng kế hoạch thất bại") //znf:allow-lang
				if isPreview {
					printPlanFooterRows(w, workspace)
				}
				return exitcode.New(exitcode.Fail, err)
			}
			sp.Success("Đã dựng kế hoạch onboarding") //znf:allow-lang
			// Logged out: the interactive wizard runs `gh auth login` itself
			// (tui.loginStep, before it rebuilds the plan), so only the headless
			// paths (dry-run / --apply / --json / --non-interactive) hard-fail here.
			if !auth.LoggedIn && !wantWizard {
				if isPreview {
					printPlanFooterRows(w, workspace)
				}
				return exitcode.New(exitcode.Fail,
					fmt.Errorf("not logged in to GitHub — run `gh auth login` (need scopes read:org, repo)"))
			}
			if auth.LoggedIn && !auth.HasScopes("read:org", "repo") {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(),
					"warning: gh token missing read:org or repo scope; discovery may be incomplete")
			}
			switch decideMode(isTTY, applyFlag, cmd.Flags().Changed("dry-run"), dryRun, jsonOut, nonInteractive) {
			case modeWizard:
				return runWizard(w, m, mSrc, workspace, sources, plans, auth.LoggedIn)
			case modeApply:
				uiOut(cmd).Header("zenify up --apply")
				return runApplyWith(w, cmd.ErrOrStderr(), plans, m, mSrc, workspace, ghRunner, gitx.ExecRunner(), nonInteractive)
			default: // modeDryRun
				if jsonOut {
					return renderPlanJSON(w, plans, auth)
				}
				uiOut(cmd).Header("zenify up")
				renderPlanTable(w, plans, auth)
				if home, herr := os.UserHomeDir(); herr == nil && home != "" {
					removed, _ := migrateUserInstalls(home, codexHomeDir(home, os.Getenv), userKitMCPs, userKeep{CodexHooks: !codexOnPath()}, nil, true)
					for _, r := range removed {
						_, _ = fmt.Fprintln(w, "sẽ gỡ bản cài cấp user (khi các bước local thành công):", r) //znf:allow-lang
					}
					if would, terr := apply.EnsureClaudeTrust(apply.ClaudeJSON(home), workspace, true); terr != nil {
						_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning: claude trust:", terr)
					} else if would {
						_, _ = fmt.Fprintf(w, "sẽ đặt projects[%q].hasTrustDialogAccepted = true trong %s\n", workspace, apply.ClaudeJSON(home)) //znf:allow-lang
					}
				}
				if owned, lerr := managed.Load(filepath.Join(workspace, ".zenify", "manifest.json")); lerr == nil {
					if rerr := renderEnvStep(w, m, mSrc, devenv.Path(workspace), owned, true); rerr != nil {
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "env: không xem trước được .zenify/.env (%v)\n", rerr) //znf:allow-lang
					}
				}
				printPlanFooterRows(w, workspace)
				return nil
			}
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the plan as a JSON envelope")
	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "never prompt — forces the headless dry-run/apply path instead of the interactive wizard")
	cmd.Flags().BoolVar(&dryRun, "dry-run", true, "preview the plan without making changes")
	cmd.Flags().StringVar(&workspace, "workspace", "", "workspace root (default: the workspace found from cwd or ~/.zenify/workspace; the wizard asks when there is none)")
	cmd.Flags().StringVar(&manifestPath, "manifest", "", "path to repos.yaml (default: manifest/repos.yaml under cwd when present, else the copy embedded in the binary)")
	cmd.Flags().StringVar(&overlayPath, "overlay", "", "path to personal overlay (default <workspace>/.zenify-overlay.yaml)")
	cmd.Flags().StringVar(&reviewer, "reviewer", "", "review engine written to ZNF_REVIEWER in <workspace>/.claude/settings.local.json: agent, codex, project or agent+project (written only with --apply)")
	cmd.Flags().BoolVar(&applyFlag, "apply", false, "apply changes without the interactive wizard (required for non-interactive/CI runs)")
	return cmd
}

// zenieMCPTimeoutMS is the zenify-zenie request timeout: review_wait blocks up to
// its timeout_s (max 900s), and Claude Code otherwise cuts every HTTP MCP request
// at 60s (measured 2026-11-17: timeout_s 57 returns, 60 and above fail at 60s).
// 960s leaves room past 900s for the reply.
const zenieMCPTimeoutMS = 960_000

// registerBrokerMCP registers the kit's Grafana/PostHog/Zenie HTTP MCP servers with
// Claude at local scope when the manifest declares a broker and claude is on
// PATH; otherwise it does nothing, so `zenify up` keeps its pre-broker
// behaviour. run must execute claude with the workspace root as cwd (callers
// pass runClaudeIn(workspace)). Failures only warn, but the first one is
// returned so a caller can hold back the user-scope cleanup. registered names
// each server now present at local scope, so the cleanup removes only those.
func registerBrokerMCP(w, errW io.Writer, workspace string, m *manifest.Manifest, run func(string, ...string) ([]byte, error)) (registered []string, first error) {
	if m == nil || m.Broker == nil {
		return nil, nil
	}
	if _, err := lookPath("claude"); err != nil {
		return nil, nil
	}
	for _, name := range []string{"grafana", "posthog", "zenie"} {
		timeout := 0
		if name == "zenie" {
			timeout = zenieMCPTimeoutMS
		}
		st, err := mcpreg.Bootstrap(mcpreg.Options{
			Spec: mcpreg.Spec{Name: "zenify-" + name, URL: strings.TrimRight(m.Broker.URL, "/") + "/mcp/" + name, TimeoutMS: timeout},
			Run:  run,
		})
		switch {
		case err != nil:
			_, _ = fmt.Fprintf(errW, "warning: zenify-%s MCP: %v (onboarding otherwise succeeded)\n", name, err)
			if first == nil {
				first = err
			}
			continue
		case st == playwright.RegAbsent:
			_, _ = fmt.Fprintf(w, "zenify-%s: registered MCP server (local scope)\n", name)
		case st == playwright.RegLegacyDefault:
			_, _ = fmt.Fprintf(w, "zenify-%s: updated MCP server (local scope)\n", name)
		case st == playwright.RegCustom:
			_, _ = fmt.Fprintf(w, "zenify-%s: custom MCP registration kept\n", name)
			continue // may be the user's own at user scope: never counted as the kit's local copy
		}
		registered = append(registered, "zenify-"+name)
	}
	return registered, first
}

// registerFigmaMCP registers the remote `zenify-figma` MCP at local scope. It
// needs no broker (each developer signs in to their own Figma via /mcp), so a
// failure only warns and a kept custom entry is left alone.
func registerFigmaMCP(w, errW io.Writer, run func(string, ...string) ([]byte, error)) {
	if _, err := lookPath("claude"); err != nil {
		return
	}
	st, err := mcpreg.BootstrapRemote(mcpreg.RemoteSpec{Name: mcpreg.FigmaName, URL: mcpreg.FigmaURL}, run)
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(errW, "warning: %s MCP: %v (onboarding otherwise succeeded)\n", mcpreg.FigmaName, err)
	case st == playwright.RegAbsent:
		_, _ = fmt.Fprintf(w, "%s: registered MCP server (local scope)\n", mcpreg.FigmaName)
	case st == playwright.RegCustom:
		_, _ = fmt.Fprintf(w, "%s: custom MCP registration kept\n", mcpreg.FigmaName)
	}
}

// registerPlaneMCP registers the stdio `zenify-plane` MCP with Claude at local
// scope when the manifest declares Plane, claude and uvx are on PATH and the
// developer has a PAT. A missing PAT or uv only prints a hint; nothing here
// fails `zenify up`. run must execute claude with the workspace root as cwd
// (callers pass runClaudeIn(workspace)); a registration failure is returned.
// registered is ["zenify-plane"] only when the server is now at local scope.
func registerPlaneMCP(w, errW io.Writer, workspace string, m *manifest.Manifest, patSet func() bool, run func(string, ...string) ([]byte, error)) (registered []string, err error) {
	if m == nil || m.Plane == nil {
		return nil, nil
	}
	if _, err := lookPath("claude"); err != nil {
		return nil, nil
	}
	if !patSet() {
		_, _ = fmt.Fprintf(w, "zenify-plane: chưa có PLANE_API_KEY, chưa đăng ký. Chạy zenify up --apply trong terminal để dán token (tạo ở %s)\n", planeTokenURL(m.Plane.URL)) //znf:allow-lang
		return nil, nil
	}
	if _, err := lookPath("uvx"); err != nil {
		_, _ = fmt.Fprintln(w, "zenify-plane: cần uv (brew install uv), cài xong chạy zenify up --apply") //znf:allow-lang
		return nil, nil
	}
	st, err := mcpreg.BootstrapStdio(mcpreg.StdioSpec{Name: "zenify-plane", Command: "zenify", Args: []string{"plane-mcp"}}, run)
	switch {
	case errors.Is(err, context.DeadlineExceeded): // err is returned on purpose: up keeps the user-level install (all-or-nothing). `claude mcp get` health-checks the server; a cold uvx outlasts claudeMCPTimeout
		_, _ = fmt.Fprintln(w, "zenify-plane: kiểm tra quá thời gian (có thể uvx đang tải lần đầu), chưa đổi gì; chạy lại zenify up --apply sau") //znf:allow-lang
	case err != nil:
		_, _ = fmt.Fprintf(errW, "warning: zenify-plane MCP: %v (onboarding otherwise succeeded)\n", err)
	case st == playwright.RegAbsent:
		_, _ = fmt.Fprintln(w, "zenify-plane: registered MCP server (local scope)")
		_, _ = fmt.Fprintln(w, "zenify-plane: lần đầu uvx tải Python, nếu /mcp báo lỗi kết nối thì mở lại Claude Code") //znf:allow-lang
	case st == playwright.RegLegacyDefault:
		_, _ = fmt.Fprintln(w, "zenify-plane: updated MCP server (local scope)")
	case st == playwright.RegCustom:
		_, _ = fmt.Fprintln(w, "zenify-plane: custom MCP registration kept")
		return nil, nil // may be the user's own at user scope: never counted as the kit's local copy
	}
	if err != nil {
		return nil, err
	}
	return []string{"zenify-plane"}, nil
}

// claudeMCPTimeout bounds every `claude` call the kit makes (`mcp get`/`add-json`/`remove`,
// `plugin` commands). It is 60s because `claude mcp get` health-checks the server: measured
// at 26-27s for zenify-grafana on 2026-11-05.
var claudeMCPTimeout = 60 * time.Second

// runClaudeBounded runs one command with claudeMCPTimeout in the current
// directory (see runClaudeIn).
func runClaudeBounded(n string, args ...string) ([]byte, error) {
	return runClaudeIn("")(n, args...)
}

// unwireLocalHooks takes the kit hooks, git-guard and Codex hooks back out of
// the workspace when up kept the user-level install after a failed local step:
// ForceLocal already wrote them, and with the user copy still present that
// hook would run twice. Each of the three is checked on its own, because a
// migration that stopped part-way removes some user copies and not others; a
// workspace copy whose user copy is gone stays.
func unwireLocalHooks(home, codexHome, workspace string, errW io.Writer) {
	user, local := apply.UserSettings(home), apply.WorkspaceLocalSettings(workspace)
	if ok, err := apply.HasUserKitHooks(user); err == nil && ok {
		if _, err := apply.RemoveGlobalHooks(local, false); err != nil {
			_, _ = fmt.Fprintln(errW, "warning: local hooks:", err)
		}
	}
	if ok, err := removeGuard(user, true); err == nil && ok { // legacy script too, as ensure's gate
		if _, err := removeGuard(local, false); err != nil {
			_, _ = fmt.Fprintln(errW, "warning: local git-guard:", err)
		}
	}
	if ch, err := apply.RemoveCodexHooks(codexHome, true); err == nil && ch.Removed > 0 {
		if _, err := apply.RemoveCodexHooks(filepath.Join(workspace, ".codex"), false); err != nil {
			_, _ = fmt.Fprintln(errW, "warning: local codex hooks:", err)
		}
	}
}
