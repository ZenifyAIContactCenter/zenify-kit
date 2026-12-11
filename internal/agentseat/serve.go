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
)

// Caller is zenie's MCP endpoint; *zenieclient.Client satisfies it.
type Caller interface {
	Call(ctx context.Context, tool string, args any, out any) error
}

// Job is one body job_wait returns: a new job, or a followup when PrevRunID is set.
type Job struct {
	RunID     string `json:"run_id"`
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
	MainCheckout string   `json:"main_checkout,omitempty"`
	Out          string   `json:"out"`
	Tmux         string   `json:"tmux"`
	Allowed      []string `json:"allowed"`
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

	WaitS          int           // job_wait timeout_s (840)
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
	job       Job
	info      RunInfo
	phase     string
	started   time.Time
	timeoutS  int
	seen      string // mark of the last report.json looked at
	lastBeat  time.Time
	sessionOf string // tmux session this run's turns happen in
}

// Daemon is the serve loop of one personal seat.
type Daemon struct {
	cfg         Config
	machine     Machine
	sandbox     bool
	sandboxNote string
	cur         *activeRun
	last        RunInfo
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
			d.sleep(ctx, d.cfg.PreflightSleep)
			continue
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
			d.sleep(ctx, d.cfg.PreflightSleep)
			return
		}
		d.logf("job_wait: %v", r.err)
		d.sleep(ctx, d.cfg.ErrBackoff)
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

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (d *Daemon) release(ctx context.Context, runID, reason string) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := d.cfg.Caller.Call(rctx, "job_release", d.args(map[string]any{"run_id": runID, "reason": truncate(reason, 500)}), nil); err != nil {
		d.logf("job_release %s: %v", runID, err)
	}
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
	wt := filepath.Join(d.cfg.Workspace, "worktrees", j.Repo+"-"+itemSlug(j)+"-"+shortID(j.RunID))
	if err := d.addWorktree(repoDir, wt, j.Branch, j.Ref); err != nil {
		return err
	}
	common, err := d.cfg.Git.Run(wt, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("git common dir: %w", err)
	}
	rd := RunDir(d.cfg.Home, j.RunID)
	out := filepath.Join(rd, "out")
	info := RunInfo{RunID: j.RunID, Worktree: wt, GitCommonDir: strings.TrimSpace(string(common)), Out: out, Tmux: tmuxName(j.RunID)}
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
	if err := SaveRun(d.cfg.Home, info); err != nil {
		return err
	}
	return d.launch(j, info, []string{"--remote-control", "--permission-mode", "bypassPermissions", "--disallowedTools", "AskUserQuestion"}, j.Prompt)
}

// addWorktree creates the run's worktree: a branch already on origin (autofix on a PR branch) is checked out
// tracking origin; otherwise a new branch starts from origin/<ref>. An existing worktree directory is reused.
func (d *Daemon) addWorktree(repoDir, wt, branch, ref string) error {
	if _, err := os.Stat(wt); err == nil {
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
	case d.gitHas(repoDir, "refs/remotes/origin/"+branch):
		_, err = d.cfg.Git.Run(repoDir, "worktree", "add", "--track", "-b", branch, wt, "origin/"+branch)
	case d.gitHas(repoDir, "refs/heads/"+branch):
		_, err = d.cfg.Git.Run(repoDir, "worktree", "add", wt, branch)
	default:
		_, err = d.cfg.Git.Run(repoDir, "worktree", "add", wt, "-b", branch, "origin/"+ref)
	}
	if err != nil {
		return fmt.Errorf("git worktree add: %w", err)
	}
	return nil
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

// launch writes the run's settings and prompt and starts claude in a new tmux session in the run's worktree.
func (d *Daemon) launch(j Job, info RunInfo, flags []string, prompt string) error {
	rd := RunDir(d.cfg.Home, j.RunID)
	settings, err := SessionSettings(SettingsOptions{
		Worktree: info.Worktree, GitCommonDir: info.GitCommonDir, OutDir: info.Out, Home: d.cfg.Home,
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
		Name: info.Tmux, Dir: info.Worktree, PromptFile: promptPath, ScriptPath: filepath.Join(rd, "run.sh"),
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
		if err := d.cfg.Runner.Inject(Session{Name: prev.Tmux}, j.Message); err == nil {
			info := prev
			info.RunID = j.RunID
			if err := SaveRun(d.cfg.Home, info); err != nil {
				return err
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
	info := RunInfo{RunID: j.RunID, Worktree: prev.Worktree, GitCommonDir: prev.GitCommonDir, Out: out, Tmux: tmuxName(j.RunID)}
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
		if !d.cfg.Runner.Alive(Session{Name: r.info.Tmux}) {
			d.free() // the followup will resume the session
		}
		return
	}
	now := d.cfg.Now()
	if !d.cfg.Runner.Alive(Session{Name: r.info.Tmux}) {
		// The session may have written its last report just before it ended.
		if d.takeReport(ctx, r) {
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
		var out struct {
			OK bool `json:"ok"`
		}
		hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := d.cfg.Caller.Call(hctx, "job_heartbeat", d.args(map[string]any{"run_id": r.job.RunID}), &out)
		cancel()
		switch {
		case err != nil:
			d.logf("job_heartbeat %s: %v", r.job.RunID, err)
		case !out.OK:
			d.logf("run %s: zenie no longer holds this job for this machine; dropped", r.job.RunID)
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
	mark := fmt.Sprintf("%d-%d", fi.ModTime().UnixNano(), fi.Size())
	if mark == r.seen {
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
	r.seen = mark
	oc, _ := rep["outcome"].(string)
	if oc == "" || oc == "none" {
		return false // FR-4.8: a turn without an outcome sends nothing
	}
	rep["run_id"] = r.job.RunID
	err = d.sendReport(ctx, rep)
	var te *zenieclient.ToolError
	switch {
	case err == nil:
	case errors.As(err, &te) && te.Code == "stale_run":
		d.logf("run %s: report refused as stale; dropped", r.job.RunID)
		d.free()
		return true
	case errors.As(err, &te) && te.Code == "bad_report":
		d.logf("run %s: report refused: %v", r.job.RunID, err)
		d.release(ctx, r.job.RunID, "bad_report")
		d.free()
		return true
	default:
		d.logf("run %s: report not delivered: %v", r.job.RunID, err)
		d.release(ctx, r.job.RunID, "report_failed")
		d.free()
		return true
	}
	if oc == "await" {
		if id, _ := rep["await_id"].(string); safeIDRE.MatchString(id) {
			f, err := os.OpenFile(filepath.Join(r.info.Out, "await-before.txt"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600) //nolint:gosec // G304 -- the run's own out dir
			if err == nil {
				_, _ = f.WriteString(id + ".json\n")
				_ = f.Close()
			}
		}
		r.phase = phaseAwaiting
		d.setState(true, "")
		return true
	}
	// pr, moved, no_change, seat_limit, failed: the machine is free again and this run is no longer read, so one
	// head_sha is never reported twice; the session stays for followups.
	d.free()
	return true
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

var nonAlnumRE = regexp.MustCompile(`[^a-z0-9-]+`)

// itemSlug is the Plane key of the job's item in lower case ("zen-12"), as it appears in the branch.
func itemSlug(j Job) string {
	if j.Item != nil {
		if s := strings.Trim(nonAlnumRE.ReplaceAllString(strings.ToLower(j.Item.Key), "-"), "-"); s != "" {
			return s
		}
	}
	return "job"
}

func shortID(runID string) string {
	s := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(runID))
	if len(s) > 8 {
		s = s[:8]
	}
	return s
}
