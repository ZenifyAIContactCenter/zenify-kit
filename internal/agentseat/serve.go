package agentseat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/zenieclient"
)

// DefaultJobTimeoutS bounds a job whose body names no timeout_s.
const DefaultJobTimeoutS = 3600

const (
	phaseRunning  = "running"  // the session works; the daemon heartbeats and watches the deadline
	phaseAwaiting = "awaiting" // reported an await: busy, waiting for the followup, no lease to renew
	phaseDone     = "done"     // nothing running: state.json keeps the last run id for followups but a restart does not recover it
)

// Caller is zenie's MCP endpoint; *zenieclient.Client satisfies it.
type Caller interface {
	Call(ctx context.Context, tool string, args any, out any) error
}

// Job is one body job_wait returns: a new job, or a followup when PrevRunID is set.
type Job struct {
	RunID string `json:"run_id"`
	// WorkdirID names the job's chain: every run of one item shares it, and so its worktree.
	WorkdirID string `json:"workdir_id"`
	PrevRunID string `json:"prev_run_id"`
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
	Repo      string `json:"repo"`
	Ref       string `json:"ref"`
	Branch    string `json:"branch"`
	Prompt    string `json:"prompt"`
	Kind      string `json:"kind"`
	TimeoutS  int    `json:"timeout_s"`
	Item      *struct {
		Key string `json:"key"`
	} `json:"item"`
	// Raw is the body as received; it becomes in/job.json.
	Raw json.RawMessage `json:"-"`
}

// Session is one tmux session running Claude Code.
type Session struct{ Name string }

// LaunchSpec is what a Runner needs to start `claude` in a tmux session. Args are
// claude's flags up to and including --settings <file>; the prompt (read from
// PromptFile) always comes after them, never right after --remote-control, which
// would swallow it.
type LaunchSpec struct {
	Name       string
	Dir        string
	Env        map[string]string
	Args       []string
	PromptFile string
	ScriptPath string
}

// Runner starts and drives the tmux sessions; the real one is tmuxRunner.
type Runner interface {
	Start(spec LaunchSpec) (Session, error)
	Inject(s Session, text string) error
	Alive(s Session) bool
	Kill(s Session)
}

// RunInfo is runs/<run_id>/run.json: what `agent guard` and a followup need to know of a run.
type RunInfo struct {
	RunID        string `json:"run_id"`
	Worktree     string `json:"worktree"`
	GitCommonDir string `json:"git_common_dir"`
	// MainCheckout is the repo's own checkout: the guard keeps Bash away from it.
	MainCheckout string `json:"main_checkout,omitempty"`
	// Branch is the job's feature branch: the only one the run may push. Workspace is the workspace root the
	// session runs at (the Bash guard resolves relative paths against it).
	Branch    string   `json:"branch,omitempty"`
	Workspace string   `json:"workspace,omitempty"`
	Out       string   `json:"out"`
	Tmux      string   `json:"tmux"`
	Allowed   []string `json:"allowed"`
}

// RunDir is the directory of one run under the daemon's.
func RunDir(home, runID string) string { return filepath.Join(Dir(home), "runs", runID) }

// LoadRun reads run.json; ok is false when the run has none.
func LoadRun(home, runID string) (ri RunInfo, ok bool, err error) {
	if !safeIDRE.MatchString(runID) {
		return RunInfo{}, false, fmt.Errorf("run id %q is not usable", runID)
	}
	b, err := os.ReadFile(filepath.Join(RunDir(home, runID), "run.json")) //nolint:gosec // G304 -- runID is validated by safeID
	if errors.Is(err, fs.ErrNotExist) {
		return RunInfo{}, false, nil
	}
	if err != nil {
		return RunInfo{}, false, err
	}
	if err := json.Unmarshal(b, &ri); err != nil {
		return RunInfo{}, false, fmt.Errorf("run.json of %s: %w", runID, err)
	}
	return ri, true, nil
}

// SaveRun writes run.json.
func SaveRun(home string, ri RunInfo) error {
	b, err := json.MarshalIndent(ri, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(RunDir(home, ri.RunID), "run.json"), append(b, '\n'))
}

// Config is everything the daemon touches; each side effect is a field a test replaces.
type Config struct {
	Home      string
	Workspace string
	AwaitDir  string
	Exe       string
	GOOS      string
	// RepoPath maps a manifest repo name to its checkout (manifest + overlay).
	RepoPath func(name string) (string, error)
	Caller   Caller
	Runner   Runner
	Git      gitx.Runner
	Look     func(string) (string, error)
	Probe    func(path string) (string, error)
	// AuthOK reports whether claude is logged in; nil means "cannot tell" (never blocks).
	AuthOK func() error
	Now    func() time.Time
	Log    io.Writer

	// CacheDirs lists the build caches the sandbox may write; nil looks for the usual ones.
	CacheDirs func() []string

	WaitS          int           // job_wait timeout_s (840)
	PendingMax     time.Duration // how long a claimed job waits for a busy daemon before it is released (30 min)
	Tick           time.Duration // supervision step while busy
	HeartbeatEvery time.Duration // 180 s
	PreflightSleep time.Duration // 60 s
	ErrBackoff     time.Duration // after a failed job_wait
	RetryDelay     time.Duration // between job_report attempts
}

func (c *Config) defaults() {
	if c.GOOS == "" {
		c.GOOS = "linux"
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = io.Discard
	}
	if c.Look == nil {
		c.Look = exec.LookPath
	}
	if c.Probe == nil {
		c.Probe = func(p string) (string, error) { b, err := os.ReadFile(p); return string(b), err } //nolint:gosec // G304 -- fixed /proc path
	}
	if c.Git == nil {
		c.Git = gitx.ExecRunner()
	}
	if c.AwaitDir == "" {
		c.AwaitDir = filepath.Join(c.Home, ".zenify", "await")
	}
	if c.PendingMax == 0 {
		c.PendingMax = 30 * time.Minute
	}
	if c.WaitS == 0 {
		c.WaitS = 840
	}
	if c.Tick == 0 {
		c.Tick = 2 * time.Second
	}
	if c.HeartbeatEvery == 0 {
		c.HeartbeatEvery = 180 * time.Second
	}
	if c.PreflightSleep == 0 {
		c.PreflightSleep = 60 * time.Second
	}
	if c.ErrBackoff == 0 {
		c.ErrBackoff = 5 * time.Second
	}
	if c.RetryDelay == 0 {
		c.RetryDelay = 2 * time.Second
	}
}

type activeRun struct {
	job      Job
	info     RunInfo
	phase    string
	started  time.Time
	timeoutS int
	seen     string // mark of the last report.json looked at
	lastBeat time.Time
	unsent   bool // the report could not reach zenie; it goes out again on the next tick
}

// Daemon is the serve loop of one personal seat.
type Daemon struct {
	cfg         Config
	machine     Machine
	sandbox     bool
	sandboxNote string
	cur         *activeRun
	last        RunInfo
	pending     []pendingJob
	recovered   bool
	caches      []string
	cachesRead  bool
}

// pendingJob is a job zenie handed over while the daemon was busy: it is heartbeated until the daemon is free.
type pendingJob struct {
	job      Job
	since    time.Time
	lastBeat time.Time
}

// NewDaemon returns the serve loop for cfg.
func NewDaemon(cfg Config) *Daemon {
	cfg.defaults()
	return &Daemon{cfg: cfg}
}

func (d *Daemon) logf(format string, a ...any) {
	_, _ = fmt.Fprintf(d.cfg.Log, d.cfg.Now().Format(time.RFC3339)+" "+format+"\n", a...)
}

func (d *Daemon) sleep(ctx context.Context, dur time.Duration) {
	t := time.NewTimer(dur)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// pause waits dur between two job_wait calls. The current run and the waiting jobs are still looked after on every
// tick: the job_wait loop ticks only while a call is open, and dur may be longer than Tick. It ends early when the run
// ends, so that a waiting job starts and the next job_wait sets the state again.
func (d *Daemon) pause(ctx context.Context, dur time.Duration) {
	for left := dur; left > 0 && ctx.Err() == nil; left -= d.cfg.Tick {
		d.sleep(ctx, min(left, d.cfg.Tick))
		if ctx.Err() != nil {
			return
		}
		busy := d.cur != nil
		d.servicePending(ctx)
		d.supervise(ctx)
		if busy && d.cur == nil {
			return
		}
	}
}

// Serve polls zenie until ctx ends. It never returns an error for a failed job.
func (d *Daemon) Serve(ctx context.Context) error {
	ok, why := SandboxAvailable(d.cfg.GOOS, d.cfg.Probe, d.cfg.Look)
	d.sandbox = ok
	d.sandboxNote = "on"
	if !ok {
		d.sandboxNote = "off (" + why + ")"
	}
	for ctx.Err() == nil {
		if reason := d.preflight(); reason != "" {
			d.setState(false, reason)
			if d.cur != nil {
				// A run is still going: it keeps its lease and its report goes out; only new jobs wait for preflight.
				d.servicePending(ctx)
				d.supervise(ctx)
				d.sleep(ctx, d.cfg.Tick)
				continue
			}
			d.sleep(ctx, d.cfg.PreflightSleep)
			continue
		}
		if !d.recovered {
			d.recovered = true
			d.recover(ctx)
		}
		d.step(ctx)
	}
	d.setState(false, "stopped")
	return nil
}

// preflight returns why the daemon must not poll, or "".
func (d *Daemon) preflight() string {
	for _, b := range []string{"tmux", "claude", "gh"} {
		if _, err := d.cfg.Look(b); err != nil {
			return b + " is not on PATH"
		}
	}
	m, ok, err := Load(d.cfg.Home)
	if err != nil {
		return err.Error()
	}
	if !ok {
		return "this machine is not registered; run `zenify agent register`"
	}
	d.machine = m
	if d.cfg.AuthOK != nil {
		if err := d.cfg.AuthOK(); err != nil {
			return "claude is not logged in: " + err.Error()
		}
	}
	return ""
}

func (d *Daemon) setState(polling bool, reason string) {
	s := State{Polling: polling, Reason: reason, Sandbox: d.sandboxNote, UpdatedAt: d.cfg.Now()}
	ri := d.last
	if d.cur != nil {
		ri = d.cur.info
	}
	s.RunID, s.Tmux, s.Worktree = ri.RunID, ri.Tmux, ri.Worktree
	switch {
	case d.cur != nil:
		s.Phase = d.cur.phase
	case ri.RunID != "":
		s.Phase = phaseDone
	case !d.recovered:
		// Not looked at yet (a preflight failure comes first): keep what the last daemon left for recover.
		if old, ok, _ := LoadState(d.cfg.Home); ok {
			s.RunID, s.Tmux, s.Worktree, s.Phase = old.RunID, old.Tmux, old.Worktree, old.Phase
		}
	}
	if err := SaveState(d.cfg.Home, s); err != nil {
		d.logf("state.json: %v", err)
	}
}

func (d *Daemon) args(extra map[string]any) map[string]any {
	a := map[string]any{"machine_id": d.machine.ID, "machine_secret": d.machine.Secret}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

type waitResult struct {
	job *Job
	err error
}

func (d *Daemon) jobWait(ctx context.Context, busy bool) waitResult {
	var out struct {
		Job json.RawMessage `json:"job"`
	}
	err := d.cfg.Caller.Call(ctx, "job_wait", d.args(map[string]any{"timeout_s": d.cfg.WaitS, "busy": busy}), &out)
	if err != nil {
		return waitResult{err: err}
	}
	if len(out.Job) == 0 || string(out.Job) == "null" {
		return waitResult{}
	}
	var j Job
	if err := json.Unmarshal(out.Job, &j); err != nil {
		return waitResult{err: fmt.Errorf("job_wait: job is not an object: %w", err)}
	}
	j.Raw = out.Job
	return waitResult{job: &j}
}

// step is one job_wait: while a run is busy the wait is pinned-only and the run is supervised on every tick.
func (d *Daemon) step(ctx context.Context) {
	if d.cur == nil && len(d.pending) > 0 {
		j := d.pending[0].job
		d.pending = d.pending[1:]
		d.accept(ctx, j)
		return
	}
	busy := d.cur != nil
	d.setState(true, "")
	wctx, cancel := context.WithTimeout(ctx, time.Duration(d.cfg.WaitS)*time.Second+time.Minute)
	defer cancel()
	ch := make(chan waitResult, 1)
	go func() { ch <- d.jobWait(wctx, busy) }()
	var tick <-chan time.Time
	if busy {
		t := time.NewTicker(d.cfg.Tick)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			d.servicePending(ctx)
			d.supervise(ctx)
			if d.cur == nil {
				// Free now: end the pinned-only wait and ask again for any job. A job that came back meanwhile is still taken.
				cancel()
				d.afterWait(ctx, <-ch)
				return
			}
		case r := <-ch:
			d.afterWait(ctx, r)
			return
		}
	}
}

func (d *Daemon) afterWait(ctx context.Context, r waitResult) {
	if r.err != nil {
		if ctx.Err() != nil || errors.Is(r.err, context.Canceled) {
			return
		}
		var te *zenieclient.ToolError
		if errors.As(r.err, &te) && te.Code == "machine_auth" {
			d.setState(false, "zenie no longer knows this seat; run `zenify agent register`")
			d.pause(ctx, d.cfg.PreflightSleep)
			return
		}
		d.logf("job_wait: %v", r.err)
		d.pause(ctx, d.cfg.ErrBackoff)
		return
	}
	if r.job != nil {
		d.accept(ctx, *r.job)
	}
}

var safeIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
var safeRefRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)

func (d *Daemon) accept(ctx context.Context, j Job) {
	if !safeIDRE.MatchString(j.RunID) || (j.PrevRunID != "" && !safeIDRE.MatchString(j.PrevRunID)) {
		d.logf("job with an unusable run_id %q: ignored", j.RunID)
		return
	}
	if d.cur != nil && j.PrevRunID != d.cur.job.RunID {
		// Busy: this job must not take the current run's place. It waits, heartbeated, until the daemon is free.
		d.hold(j)
		return
	}
	var err error
	if j.PrevRunID != "" {
		err = d.startFollowup(j)
	} else {
		err = d.startNew(j)
	}
	if err != nil {
		d.logf("run %s: %v", j.RunID, err)
		d.release(ctx, j.RunID, truncate("start_failed: "+err.Error(), 500))
		return
	}
	d.logf("run %s started in %s", j.RunID, d.cur.info.Tmux)
	d.setState(true, "")
}

func (d *Daemon) hold(j Job) {
	for _, p := range d.pending {
		if p.job.RunID == j.RunID {
			return
		}
	}
	now := d.cfg.Now()
	d.pending = append(d.pending, pendingJob{job: j, since: now, lastBeat: now})
	d.logf("run %s: busy with %s; the job waits", j.RunID, d.cur.job.RunID)
}

// servicePending keeps the waiting jobs' leases alive and gives back one that waited too long.
func (d *Daemon) servicePending(ctx context.Context) {
	now := d.cfg.Now()
	kept := d.pending[:0]
	for _, p := range d.pending {
		switch {
		case now.Sub(p.since) > d.cfg.PendingMax:
			d.logf("run %s: waited %s for a free daemon; released", p.job.RunID, d.cfg.PendingMax)
			d.release(ctx, p.job.RunID, "busy")
			continue
		case now.Sub(p.lastBeat) >= d.cfg.HeartbeatEvery:
			p.lastBeat = now
			ok, err := d.heartbeat(ctx, p.job.RunID)
			if err != nil {
				d.logf("job_heartbeat %s: %v", p.job.RunID, err)
			} else if !ok {
				d.logf("run %s: zenie no longer holds this waiting job for this machine; dropped", p.job.RunID)
				continue
			}
		}
		kept = append(kept, p)
	}
	d.pending = kept
}

// heartbeat renews the lease of runID; ok is false when the job is no longer this machine's.
func (d *Daemon) heartbeat(ctx context.Context, runID string) (ok bool, err error) {
	var out struct {
		OK bool `json:"ok"`
	}
	hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := d.cfg.Caller.Call(hctx, "job_heartbeat", d.args(map[string]any{"run_id": runID}), &out); err != nil {
		return false, err
	}
	return out.OK, nil
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// release gives runID back; false when zenie could not be reached, so it does not know.
func (d *Daemon) release(ctx context.Context, runID, reason string) bool {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := d.cfg.Caller.Call(rctx, "job_release", d.args(map[string]any{"run_id": runID, "reason": truncate(reason, 500)}), nil); err != nil {
		d.logf("job_release %s: %v", runID, err)
		var te *zenieclient.ToolError
		return errors.As(err, &te)
	}
	return true
}

func (d *Daemon) startNew(j Job) error {
	if j.Repo == "" || j.Branch == "" || j.Ref == "" || j.Prompt == "" {
		return errors.New("the job lacks repo, ref, branch or prompt")
	}
	if !safeIDRE.MatchString(j.Repo) || !safeRefRE.MatchString(j.Branch) || !safeRefRE.MatchString(j.Ref) {
		return errors.New("the job has an unusable repo, branch or ref")
	}
	repoDir, err := d.cfg.RepoPath(j.Repo)
	if err != nil {
		return err
	}
	wd := j.WorkdirID
	if wd == "" {
		wd = j.RunID
	}
	if !safeIDRE.MatchString(wd) {
		return errors.New("the job has an unusable workdir_id")
	}
	wt := filepath.Join(d.cfg.Workspace, "worktrees", j.Repo+"-"+wd)
	if err := d.addWorktree(repoDir, wt, j.Branch, j.Ref); err != nil {
		return err
	}
	common, err := d.cfg.Git.Run(wt, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("git common dir: %w", err)
	}
	rd := RunDir(d.cfg.Home, j.RunID)
	out := filepath.Join(rd, "out")
	info := RunInfo{RunID: j.RunID, Worktree: wt, GitCommonDir: strings.TrimSpace(string(common)), Out: out, Tmux: tmuxName(j.RunID), MainCheckout: repoDir, Branch: j.Branch, Workspace: d.cfg.Workspace}
	info.Allowed = []string{wt, info.GitCommonDir, out, d.cfg.AwaitDir}
	for _, p := range []string{filepath.Join(rd, "in"), out, d.cfg.AwaitDir} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	if err := writeFile(filepath.Join(rd, "in", "job.json"), append([]byte(j.Raw), '\n')); err != nil {
		return err
	}
	if err := d.writeAwaitBefore(out); err != nil {
		return err
	}
	if h, err := d.cfg.Git.Run(wt, "rev-parse", "HEAD"); err == nil && strings.TrimSpace(string(h)) != "" {
		// Where the run begins: the report tells a run that committed from one that only found a PR.
		_ = writeFile(filepath.Join(out, "head-before.txt"), []byte(strings.TrimSpace(string(h))+"\n"))
	}
	if err := SaveRun(d.cfg.Home, info); err != nil {
		return err
	}
	prompt := insertWorktreeLine(j.Prompt, wt, j.Branch, repoDir)
	return d.launch(j, info, []string{"--remote-control", "--permission-mode", "bypassPermissions", "--disallowedTools", "AskUserQuestion"}, prompt)
}

// addWorktree creates the worktree of a job's chain at wt (named by the job's workdir_id). A directory already
// there is the chain's own and is reused only when it is on the job's branch. A branch that exists locally is checked
// out as it is (never `-b` again) unless another worktree holds it; one only on origin is checked out tracking
// origin; otherwise a new branch starts from origin/<ref>.
func (d *Daemon) addWorktree(repoDir, wt, branch, ref string) error {
	if _, err := os.Stat(wt); err == nil {
		out, err := d.cfg.Git.Run(wt, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return fmt.Errorf("worktree directory %s exists but is not a git worktree: %w", wt, err)
		}
		if got := strings.TrimSpace(string(out)); got != branch {
			return fmt.Errorf("worktree directory %s exists on branch %s, not %s; not reusing it", wt, got, branch)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil { //nolint:gosec // G301 -- a workspace directory, not a secret
		return err
	}
	if _, err := d.cfg.Git.Run(repoDir, "fetch", "origin"); err != nil {
		return fmt.Errorf("git fetch origin: %w", err)
	}
	var err error
	switch {
	case d.gitHas(repoDir, "refs/heads/"+branch):
		if at := d.checkedOutAt(repoDir, branch); at != "" {
			return fmt.Errorf("branch %s is already checked out in %s, which is not this job's worktree", branch, at)
		}
		_, err = d.cfg.Git.Run(repoDir, "worktree", "add", wt, branch)
	case d.gitHas(repoDir, "refs/remotes/origin/"+branch):
		_, err = d.cfg.Git.Run(repoDir, "worktree", "add", "--track", "-b", branch, wt, "origin/"+branch)
	default:
		_, err = d.cfg.Git.Run(repoDir, "worktree", "add", wt, "-b", branch, "origin/"+ref)
	}
	if err != nil {
		return fmt.Errorf("git worktree add: %w", err)
	}
	return nil
}

// checkedOutAt is the path of the worktree that has branch checked out, or "".
func (d *Daemon) checkedOutAt(repoDir, branch string) string {
	out, err := d.cfg.Git.Run(repoDir, "worktree", "list", "--porcelain")
	if err != nil {
		return ""
	}
	path := ""
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "worktree "):
			path = strings.TrimPrefix(l, "worktree ")
		case l == "branch refs/heads/"+branch:
			return path
		}
	}
	return ""
}

func (d *Daemon) gitHas(repoDir, ref string) bool {
	_, err := d.cfg.Git.Run(repoDir, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

func (d *Daemon) writeAwaitBefore(out string) error {
	var names []string
	if es, err := os.ReadDir(d.cfg.AwaitDir); err == nil {
		for _, e := range es {
			if n := e.Name(); !e.IsDir() && strings.HasSuffix(n, ".json") && !strings.HasPrefix(n, ".") {
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	return writeFile(filepath.Join(out, "await-before.txt"), []byte(strings.Join(names, "\n")+"\n"))
}

// launch writes the run's settings and prompt and starts claude in a new tmux session at the workspace root: there
// the workspace-local znf plugin and zenie MCP exist and Claude asks no trust question; the prompt names the worktree.
func (d *Daemon) launch(j Job, info RunInfo, flags []string, prompt string) error {
	rd := RunDir(d.cfg.Home, j.RunID)
	settings, err := SessionSettings(SettingsOptions{
		Worktree: info.Worktree, GitCommonDir: info.GitCommonDir, OutDir: info.Out, Home: d.cfg.Home,
		AwaitDir: d.cfg.AwaitDir, ExtraWrite: d.cacheDirs(),
		RunID: j.RunID, Exe: d.cfg.Exe, Sandbox: d.sandbox,
	})
	if err != nil {
		return err
	}
	settingsPath := filepath.Join(rd, "settings.json")
	promptPath := filepath.Join(rd, "prompt.txt")
	if err := writeFile(settingsPath, append(settings, '\n')); err != nil {
		return err
	}
	if err := writeFile(promptPath, []byte(prompt)); err != nil {
		return err
	}
	spec := LaunchSpec{
		Name: info.Tmux, Dir: d.cfg.Workspace, PromptFile: promptPath, ScriptPath: filepath.Join(rd, "run.sh"),
		Args: append(flags, "--settings", settingsPath),
		Env: map[string]string{
			"ZNF_AUTONOMOUS": "1", "ZNF_AWAIT": "end-turn", "ZNF_TASK_ID": j.RunID,
			"ZENIFY_PLANE_GUARD": "read", "ZNF_OUT": info.Out,
		},
	}
	s, err := d.cfg.Runner.Start(spec)
	if err != nil {
		return fmt.Errorf("tmux: %w", err)
	}
	info.Tmux = s.Name
	d.begin(j, info)
	return nil
}

func (d *Daemon) begin(j Job, info RunInfo) {
	t := j.TimeoutS
	if t <= 0 {
		t = DefaultJobTimeoutS
	}
	now := d.cfg.Now()
	d.cur = &activeRun{job: j, info: info, phase: phaseRunning, started: now, timeoutS: t, lastBeat: now}
}

// startFollowup answers an await: into the live session of the previous run, else into a resumed one.
func (d *Daemon) startFollowup(j Job) error {
	prev, ok, err := LoadRun(d.cfg.Home, j.PrevRunID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no record of the previous run %s on this machine", j.PrevRunID)
	}
	if j.Message == "" {
		return errors.New("the followup has no message")
	}
	if d.cfg.Runner.Alive(Session{Name: prev.Tmux}) {
		// A report left from an earlier turn must not be taken for this one.
		_ = os.Remove(filepath.Join(prev.Out, "report.json"))
		// recover reads the job and its start time (the file's mtime) from the run's own in/job.json. Written before the
		// inject: a failure here releases a job the session never saw.
		rd := RunDir(d.cfg.Home, j.RunID)
		if err := os.MkdirAll(filepath.Join(rd, "in"), 0o700); err != nil {
			return err
		}
		if err := writeFile(filepath.Join(rd, "in", "job.json"), append([]byte(j.Raw), '\n')); err != nil {
			return err
		}
		if err := d.cfg.Runner.Inject(Session{Name: prev.Tmux}, j.Message); err == nil {
			info := prev
			info.RunID = j.RunID
			// The session already has the message: never release it from here, only lose restart recovery.
			if err := SaveRun(d.cfg.Home, info); err != nil {
				d.logf("run %s: saving the run record failed (%v): it is supervised but not recoverable after a restart", j.RunID, err)
			}
			d.begin(j, info)
			return nil
		} else {
			d.logf("run %s: inject into %s failed (%v): resuming instead", j.RunID, prev.Tmux, err)
		}
	}
	if !safeIDRE.MatchString(j.SessionID) {
		return errors.New("the followup has no usable session_id to resume")
	}
	if _, err := os.Stat(prev.Worktree); err != nil {
		return fmt.Errorf("worktree of the previous run is gone: %w", err)
	}
	rd := RunDir(d.cfg.Home, j.RunID)
	out := filepath.Join(rd, "out")
	info := prev // every field of the chain's run (MainCheckout, Branch, Workspace...) carries over
	info.RunID, info.Out, info.Tmux = j.RunID, out, tmuxName(j.RunID)
	info.Allowed = []string{info.Worktree, info.GitCommonDir, out, d.cfg.AwaitDir}
	for _, p := range []string{filepath.Join(rd, "in"), out, d.cfg.AwaitDir} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	if err := writeFile(filepath.Join(rd, "in", "job.json"), append([]byte(j.Raw), '\n')); err != nil {
		return err
	}
	if err := d.writeAwaitBefore(out); err != nil {
		return err
	}
	// What the chain already reported (a pr, a moved) still counts in the new out dir.
	if prevSent := loadSent(prev.Out); len(prevSent.Outcomes) > 0 {
		d.writeSent(out, sentMarker{Outcomes: prevSent.Outcomes})
	}
	if err := SaveRun(d.cfg.Home, info); err != nil {
		return err
	}
	return d.launch(j, info, []string{"--resume", j.SessionID, "--remote-control", "--permission-mode", "bypassPermissions", "--disallowedTools", "AskUserQuestion"}, j.Message)
}

// supervise looks at the current run once: its report, its session, its deadline, its lease.
func (d *Daemon) supervise(ctx context.Context) {
	r := d.cur
	if r == nil {
		return
	}
	if d.takeReport(ctx, r) {
		return
	}
	if r.phase == phaseAwaiting {
		if !r.unsent && !d.cfg.Runner.Alive(Session{Name: r.info.Tmux}) {
			d.free() // the followup will resume the session
		}
		return
	}
	now := d.cfg.Now()
	// A dead session with an unsent report is not a failed run: only its deadline or a lost lease ends it.
	if !r.unsent && !d.cfg.Runner.Alive(Session{Name: r.info.Tmux}) {
		// The session may have written its last report just before it ended.
		if d.takeReport(ctx, r) || r.unsent {
			return
		}
		d.logf("run %s: session ended without a report", r.job.RunID)
		d.release(ctx, r.job.RunID, "session_died")
		d.free()
		return
	}
	if now.Sub(r.started) > time.Duration(r.timeoutS)*time.Second {
		d.logf("run %s: no outcome within %d s", r.job.RunID, r.timeoutS)
		d.cfg.Runner.Kill(Session{Name: r.info.Tmux})
		d.release(ctx, r.job.RunID, "timeout")
		d.free()
		return
	}
	if now.Sub(r.lastBeat) >= d.cfg.HeartbeatEvery {
		r.lastBeat = now
		ok, err := d.heartbeat(ctx, r.job.RunID)
		switch {
		case err != nil:
			d.logf("job_heartbeat %s: %v", r.job.RunID, err)
		case !ok:
			d.logf("run %s: zenie no longer holds this job for this machine; session killed", r.job.RunID)
			d.cfg.Runner.Kill(Session{Name: r.info.Tmux})
			d.free()
		}
	}
}

func (d *Daemon) free() {
	if d.cur != nil {
		d.last = d.cur.info
	}
	d.cur = nil
	d.setState(true, "")
}

// takeReport sends the run's new report.json when there is one that counts; true when the run ended or moved on.
func (d *Daemon) takeReport(ctx context.Context, r *activeRun) bool {
	path := filepath.Join(r.info.Out, "report.json")
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	mark := reportMark(fi)
	if mark == r.seen {
		return false
	}
	if loadSent(r.info.Out).Mark == mark {
		r.seen = mark // already delivered (before a restart): never twice
		return false
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304 -- the run's own out dir
	if err != nil {
		return false
	}
	var rep map[string]any
	if json.Unmarshal(b, &rep) != nil {
		return false // not complete yet; the next tick reads it again
	}
	r.seen, r.unsent = mark, false
	oc, _ := rep["outcome"].(string)
	if oc == "" || oc == "none" {
		return false // FR-4.8: a turn without an outcome sends nothing
	}
	rep["run_id"] = r.job.RunID
	err = d.sendReport(ctx, rep)
	var te *zenieclient.ToolError
	switch {
	case err == nil:
		if oc == "await" {
			// Before the mark: a restart between the two must not see this await as new.
			ensureAwaitBefore(r.info.Out, rep["await_id"])
		}
		d.markSent(r.info.Out, mark, oc)
	case errors.As(err, &te) && te.Code == "stale_run":
		d.logf("run %s: report refused as stale; dropped", r.job.RunID)
		d.markSent(r.info.Out, mark, "")
		d.free()
		return true
	case errors.As(err, &te) && te.Code == "bad_report":
		d.logf("run %s: report refused: %v", r.job.RunID, err)
		d.markSent(r.info.Out, mark, "")
		d.release(ctx, r.job.RunID, "bad_report")
		d.free()
		return true
	default:
		d.logf("run %s: report not delivered: %v", r.job.RunID, err)
		if !d.release(ctx, r.job.RunID, "report_failed") {
			r.seen, r.unsent = "", true
			return false
		}
		d.free()
		return true
	}
	if oc == "await" {
		r.phase = phaseAwaiting
		d.setState(true, "")
		return true
	}
	// pr, moved, no_change, seat_limit, failed: the machine is free again and this run is no longer read, so one
	// head_sha is never reported twice; the session stays for followups.
	d.free()
	return true
}

// ensureAwaitBefore lists the await record id in out/await-before.txt unless it is there: an await already
// delivered is then not taken for a new one by the next report.
func ensureAwaitBefore(out string, awaitID any) {
	id, _ := awaitID.(string)
	if !safeIDRE.MatchString(id) {
		return
	}
	path := filepath.Join(out, "await-before.txt")
	if b, err := os.ReadFile(path); err == nil { //nolint:gosec // G304 -- the run's own out dir
		for _, n := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(n) == id+".json" {
				return
			}
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600) //nolint:gosec // G304 -- the run's own out dir
	if err == nil {
		_, _ = f.WriteString(id + ".json\n")
		_ = f.Close()
	}
}

// sendReport is job_report with up to three attempts for a network error; a tool refusal is final.
func (d *Daemon) sendReport(ctx context.Context, rep map[string]any) error {
	var err error
	for i := 0; i < 3; i++ {
		if i > 0 {
			d.sleep(ctx, d.cfg.RetryDelay)
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = d.cfg.Caller.Call(rctx, "job_report", d.args(map[string]any{"run_id": rep["run_id"], "report": rep}), nil)
		cancel()
		var te *zenieclient.ToolError
		if err == nil || errors.As(err, &te) || ctx.Err() != nil {
			return err
		}
	}
	return err
}

func tmuxName(runID string) string {
	return "zenie-" + strings.NewReplacer(".", "_", ":", "_").Replace(runID)
}

func reportMark(fi fs.FileInfo) string {
	return fmt.Sprintf("%d-%d", fi.ModTime().UnixNano(), fi.Size())
}

// insertWorktreeLine puts the worktree notice right after the prompt's first line, which is a slash command that
// has to stay first.
func insertWorktreeLine(prompt, wt, branch, main string) string {
	line := "Worktree for this job: " + wt + " (branch " + branch + "). Work only there; never touch the repo's main checkout at " + main + "."
	first, rest, found := strings.Cut(prompt, "\n")
	if !found {
		return first + "\n" + line
	}
	return first + "\n" + line + "\n" + rest
}

// cacheDirs are the build caches the sandbox may write, looked up once.
func (d *Daemon) cacheDirs() []string {
	if !d.sandbox {
		return nil
	}
	if !d.cachesRead {
		d.cachesRead = true
		if d.cfg.CacheDirs != nil {
			d.caches = d.cfg.CacheDirs()
		} else {
			d.caches = buildCacheDirs(d.cfg.Home, goEnvVar)
		}
	}
	return d.caches
}

// buildCacheDirs: the usual package and build caches that exist under home, plus Go's own.
func buildCacheDirs(home string, goEnv func(string) string) []string {
	cands := []string{filepath.Join(home, ".npm"), filepath.Join(home, ".cache"), filepath.Join(home, "Library", "Caches"), goEnv("GOCACHE"), goEnv("GOMODCACHE")}
	var out []string
	seen := map[string]bool{}
	for _, c := range cands {
		if c == "" || !filepath.IsAbs(c) || seen[c] {
			continue
		}
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func goEnvVar(name string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "env", name).Output() //nolint:gosec // G204 -- name is a constant go env key from this package
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// recover takes back the run of a session that outlived the daemon (a restart): state.json names it, run.json and
// in/job.json describe it. A running one is heartbeated at once and then supervised; one that had reported an await
// stays busy without a lease; one zenie no longer holds is killed.
func (d *Daemon) recover(ctx context.Context) {
	s, ok, err := LoadState(d.cfg.Home)
	if err != nil || !ok || s.RunID == "" || !safeIDRE.MatchString(s.RunID) || s.Phase == phaseDone {
		return
	}
	ri, ok, err := LoadRun(d.cfg.Home, s.RunID)
	if err != nil || !ok || ri.Tmux == "" {
		return
	}
	// A session that ended while the daemon was down may have left a report no one sent: supervise sends it, or
	// releases the job when there is none.
	alive := d.cfg.Runner.Alive(Session{Name: ri.Tmux})
	j := Job{RunID: ri.RunID}
	started := d.cfg.Now()
	jobPath := filepath.Join(RunDir(d.cfg.Home, ri.RunID), "in", "job.json")
	if b, err := os.ReadFile(jobPath); err == nil { //nolint:gosec // G304 -- run id validated above
		_ = json.Unmarshal(b, &j)
		j.Raw = b
		if fi, err := os.Stat(jobPath); err == nil && fi.ModTime().Before(started) {
			started = fi.ModTime()
		}
	}
	t := j.TimeoutS
	if t <= 0 {
		t = DefaultJobTimeoutS
	}
	r := &activeRun{job: j, info: ri, phase: phaseRunning, started: started, timeoutS: t, lastBeat: d.cfg.Now()}
	if s.Phase == phaseAwaiting {
		r.phase = phaseAwaiting
	}
	if fi, err := os.Stat(filepath.Join(ri.Out, "report.json")); err == nil {
		var rep map[string]any
		if b, err := os.ReadFile(filepath.Join(ri.Out, "report.json")); err == nil && json.Unmarshal(b, &rep) == nil { //nolint:gosec // G304 -- the run's own out dir
			oc, _ := rep["outcome"].(string)
			mark := reportMark(fi)
			switch {
			case loadSent(ri.Out).Mark != mark:
				// Written but never delivered: supervise sends it. An await not sent is not an await zenie knows.
				if oc == "await" {
					r.phase = phaseRunning
				}
			case oc == "await":
				r.seen = mark
				r.phase = phaseAwaiting
				ensureAwaitBefore(ri.Out, rep["await_id"])
			case oc != "" && oc != "none":
				d.logf("run %s: its %s report was delivered before the restart; nothing to recover", ri.RunID, oc)
				return
			}
		}
	}
	if r.phase == phaseRunning && alive {
		ok, err := d.heartbeat(ctx, ri.RunID)
		switch {
		case err != nil:
			d.logf("job_heartbeat %s: %v (recovering the run anyway)", ri.RunID, err)
		case !ok:
			d.logf("run %s: zenie no longer holds the job of the surviving session %s; session killed", ri.RunID, ri.Tmux)
			d.cfg.Runner.Kill(Session{Name: ri.Tmux})
			return
		}
	}
	d.cur = r
	d.logf("run %s: recovered session %s (%s)", ri.RunID, ri.Tmux, r.phase)
	d.setState(true, "")
}

// sentMarker is out/sent.json: the report.json mark (mtime and size) last delivered to zenie and every outcome
// delivered for this chain, so a restart neither sends a report twice nor forgets that a pr went out.
type sentMarker struct {
	Mark     string   `json:"mark,omitempty"`
	Outcomes []string `json:"outcomes,omitempty"`
}

func loadSent(out string) sentMarker {
	var m sentMarker
	if b, err := os.ReadFile(filepath.Join(out, "sent.json")); err == nil { //nolint:gosec // G304 -- the run's own out dir
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (d *Daemon) writeSent(out string, m sentMarker) {
	b, err := json.Marshal(m)
	if err == nil {
		err = writeFile(filepath.Join(out, "sent.json"), append(b, '\n'))
	}
	if err != nil {
		d.logf("sent.json: %v", err)
	}
}

// markSent records that the report with this mark was delivered (or finally refused); oc is "" for a refusal.
func (d *Daemon) markSent(out, mark, oc string) {
	m := loadSent(out)
	m.Mark = mark
	if oc != "" {
		m.Outcomes = append(m.Outcomes, oc)
	}
	d.writeSent(out, m)
}
