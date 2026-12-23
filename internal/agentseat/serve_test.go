package agentseat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/zenieclient"
)

type zcall struct {
	tool string
	args map[string]any
}

// fakeZenie answers each tool from a script; job_wait with nothing queued answers {job:null} after a short pause.
type fakeZenie struct {
	mu     sync.Mutex
	calls  []zcall
	jobs   []string                               // queued job_wait bodies
	errs   map[string][]error                     // queued errors per tool
	result map[string]string                      // fixed JSON reply per tool (default {"ok":true})
	onCall func(tool string, args map[string]any) // optional hook
}

func (f *fakeZenie) Call(ctx context.Context, tool string, args any, out any) error {
	m, _ := args.(map[string]any)
	f.mu.Lock()
	f.calls = append(f.calls, zcall{tool, m})
	var err error
	if q := f.errs[tool]; len(q) > 0 {
		err, f.errs[tool] = q[0], q[1:]
	}
	reply := f.result[tool]
	if tool == "job_wait" {
		reply = `{"job":null}`
		if len(f.jobs) > 0 {
			reply, f.jobs = `{"job":`+f.jobs[0]+`}`, f.jobs[1:]
		}
	}
	hook := f.onCall
	f.mu.Unlock()
	if hook != nil {
		hook(tool, m)
	}
	if err != nil {
		return err
	}
	if tool == "job_wait" && reply == `{"job":null}` {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if reply == "" {
		reply = `{"ok":true}`
	}
	if out != nil {
		return json.Unmarshal([]byte(reply), out)
	}
	return nil
}

func (f *fakeZenie) count(tool string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.tool == tool {
			n++
		}
	}
	return n
}

func (f *fakeZenie) last(tool string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].tool == tool {
			return f.calls[i].args
		}
	}
	return nil
}

func (f *fakeZenie) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeRunner struct {
	mu      sync.Mutex
	starts  []LaunchSpec
	injects []string
	kills   []string
	alive   map[string]bool
	failInj bool
}

func (r *fakeRunner) Start(s LaunchSpec) (Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts = append(r.starts, s)
	if r.alive == nil {
		r.alive = map[string]bool{}
	}
	r.alive[s.Name] = true
	return Session{Name: s.Name}, nil
}
func (r *fakeRunner) Inject(s Session, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failInj {
		return errors.New("send-keys failed")
	}
	r.injects = append(r.injects, s.Name+"|"+text)
	return nil
}
func (r *fakeRunner) Alive(s Session) bool { r.mu.Lock(); defer r.mu.Unlock(); return r.alive[s.Name] }
func (r *fakeRunner) Kill(s Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kills = append(r.kills, s.Name)
	delete(r.alive, s.Name)
}
func (r *fakeRunner) setAlive(n string, v bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.alive == nil {
		r.alive = map[string]bool{}
	}
	r.alive[n] = v
}
func (r *fakeRunner) nStarts() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.starts) }

type fakeGit struct {
	mu       sync.Mutex
	calls    [][]string
	have     map[string]bool   // show-ref hits
	wtList   string            // `git worktree list --porcelain` output
	branchOf map[string]string // `rev-parse --abbrev-ref HEAD` per directory
}

func (g *fakeGit) Run(dir string, args ...string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, append([]string{dir}, args...))
	switch args[0] {
	case "show-ref":
		if g.have[args[len(args)-1]] {
			return nil, nil
		}
		return nil, errors.New("exit 1")
	case "rev-parse":
		if args[len(args)-2] == "--abbrev-ref" {
			if b, ok := g.branchOf[dir]; ok {
				return []byte(b + "\n"), nil
			}
			return nil, errors.New("not a git dir")
		}
		return []byte("/repos/be/.git\n"), nil
	case "worktree":
		if args[1] == "list" {
			return []byte(g.wtList), nil
		}
		for _, a := range args {
			if filepath.IsAbs(a) {
				_ = os.MkdirAll(a, 0o755)
			}
		}
	}
	return nil, nil
}

type rig struct {
	t      *testing.T
	home   string
	ws     string
	z      *fakeZenie
	run    *fakeRunner
	git    *fakeGit
	cfg    Config
	cancel context.CancelFunc
	done   chan struct{}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	home, ws := t.TempDir(), t.TempDir()
	if err := Save(home, Machine{ID: "m_1", Secret: "sec", Name: "box"}); err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, home: home, ws: ws, z: &fakeZenie{errs: map[string][]error{}, result: map[string]string{}}, run: &fakeRunner{}, git: &fakeGit{have: map[string]bool{}}}
	r.cfg = Config{
		Home: home, Workspace: ws, AwaitDir: filepath.Join(home, ".zenify", "await"), Exe: "/bin/zenify", GOOS: "linux",
		RepoPath: func(n string) (string, error) { return filepath.Join(ws, "repos", n), nil },
		Caller:   r.z, Runner: r.run, Git: r.git,
		Look:  func(string) (string, error) { return "/usr/bin/x", nil },
		Probe: func(string) (string, error) { return "", errors.New("none") },
		WaitS: 1, Tick: 5 * time.Millisecond, HeartbeatEvery: 40 * time.Millisecond, PreflightSleep: 20 * time.Millisecond,
		ErrBackoff: 5 * time.Millisecond, RetryDelay: time.Millisecond,
	}
	return r
}

func (r *rig) start() {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.cfg.Runner, r.cfg.Caller = r.run, r.z
	r.done = make(chan struct{})
	go func() { _ = NewDaemon(r.cfg).Serve(ctx); close(r.done) }()
	r.t.Cleanup(r.stop)
}

func (r *rig) stop() {
	if r.cancel != nil {
		r.cancel()
		<-r.done
		r.cancel = nil
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (r *rig) writeReport(runID, body string) {
	r.t.Helper()
	if err := WriteReport2(filepath.Join(RunDir(r.home, runID), "out"), body); err != nil {
		r.t.Fatal(err)
	}
}

// WriteReport2 writes a raw report.json (atomically, like WriteReport) for a test.
func WriteReport2(dir, body string) error {
	var rep map[string]any
	if err := json.Unmarshal([]byte(body), &rep); err != nil {
		return err
	}
	return WriteReport(dir, rep)
}

const newJob = `{"run_id":"run-aaaa1111","workdir_id":"wd-1","kind":"fix","repo":"contact-center-be","ref":"staging","branch":"sonvt/fix/zen-12-bug","prompt":"/znf:fix ZEN-12\nbody","item":{"key":"ZEN-12"},"timeout_s":600}`

func TestNewJobStartsSessionInWorktreeWithEnv(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	spec := r.run.starts[0]
	wantDir := filepath.Join(r.ws, "worktrees", "contact-center-be-wd-1")
	if spec.Dir != r.ws || spec.Name != "zenie-run-aaaa1111" {
		t.Fatalf("spec = %+v", spec)
	}
	out := filepath.Join(RunDir(r.home, "run-aaaa1111"), "out")
	for k, v := range map[string]string{"ZNF_AUTONOMOUS": "1", "ZNF_AWAIT": "end-turn", "ZNF_TASK_ID": "run-aaaa1111", "ZENIFY_PLANE_GUARD": "read", "ZNF_OUT": out} {
		if spec.Env[k] != v {
			t.Errorf("env %s = %q, want %q", k, spec.Env[k], v)
		}
	}
	// The prompt is never right after --remote-control.
	joined := strings.Join(spec.Args, " ")
	if !strings.HasPrefix(joined, "--remote-control --permission-mode bypassPermissions --disallowedTools AskUserQuestion --settings ") {
		t.Fatalf("args = %q", joined)
	}
	wantPrompt := "/znf:fix ZEN-12\nWorktree for this job: " + wantDir + " (branch sonvt/fix/zen-12-bug). Work only there; never touch the repo's main checkout at " + filepath.Join(r.ws, "repos", "contact-center-be") + ".\nbody"
	if b, _ := os.ReadFile(spec.PromptFile); string(b) != wantPrompt {
		t.Fatalf("prompt file = %q", b)
	}
	// git: fetch, then a new branch off origin/<ref>.
	var gotAdd bool
	for _, c := range r.git.calls {
		if len(c) > 2 && c[1] == "worktree" && strings.Join(c[2:], " ") == "add "+wantDir+" -b sonvt/fix/zen-12-bug origin/staging" {
			gotAdd = true
		}
	}
	if !gotAdd || r.git.calls[0][1] != "fetch" || r.git.calls[0][0] != filepath.Join(r.ws, "repos", "contact-center-be") {
		t.Fatalf("git calls = %v", r.git.calls)
	}
	ri, ok, err := LoadRun(r.home, "run-aaaa1111")
	if err != nil || !ok || ri.Worktree != wantDir || ri.MainCheckout != filepath.Join(r.ws, "repos", "contact-center-be") || ri.GitCommonDir != "/repos/be/.git" || ri.Out != out {
		t.Fatalf("run.json = %+v ok=%v err=%v", ri, ok, err)
	}
	for _, f := range []string{filepath.Join(RunDir(r.home, "run-aaaa1111"), "in", "job.json"), filepath.Join(out, "await-before.txt"), filepath.Join(RunDir(r.home, "run-aaaa1111"), "settings.json")} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if _, err := os.Stat(r.cfg.AwaitDir); err != nil {
		t.Error("await dir not created")
	}
	waitFor(t, "state", func() bool {
		s, ok, _ := LoadState(r.home)
		return ok && s.Polling && s.RunID == "run-aaaa1111" && s.Tmux == "zenie-run-aaaa1111" && s.Worktree == wantDir && s.Sandbox == "on"
	})
}

func TestBusyOnlyAsksForPinnedJobs(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	var busyWait map[string]any
	waitFor(t, "busy wait", func() bool {
		r.z.mu.Lock()
		defer r.z.mu.Unlock()
		for i := len(r.z.calls) - 1; i >= 0; i-- {
			if r.z.calls[i].tool == "job_wait" && r.z.calls[i].args["busy"] == true {
				busyWait = r.z.calls[i].args
				return true
			}
		}
		return false
	})
	if busyWait["machine_id"] != "m_1" || busyWait["machine_secret"] != "sec" {
		t.Fatalf("args = %v", busyWait)
	}
	waitFor(t, "heartbeat", func() bool { return r.z.count("job_heartbeat") > 0 })
	if hb := r.z.last("job_heartbeat"); hb["run_id"] != "run-aaaa1111" {
		t.Fatalf("heartbeat = %v", hb)
	}
}

func TestNoneReportSendsNothingPrReportIsSent(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.writeReport("run-aaaa1111", `{"outcome":"none","run_id":"run-aaaa1111"}`)
	time.Sleep(80 * time.Millisecond)
	if n := r.z.count("job_report"); n != 0 {
		t.Fatalf("job_report called %d times for outcome none", n)
	}
	r.writeReport("run-aaaa1111", `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	waitFor(t, "report", func() bool { return r.z.count("job_report") == 1 })
	a := r.z.last("job_report")
	rep, _ := a["report"].(map[string]any)
	if a["run_id"] != "run-aaaa1111" || rep["outcome"] != "pr" || rep["run_id"] != "run-aaaa1111" || a["machine_secret"] != "sec" {
		t.Fatalf("args = %v", a)
	}
	// Free again: the next wait is for any job.
	waitFor(t, "idle wait", func() bool {
		r.z.mu.Lock()
		defer r.z.mu.Unlock()
		c := r.z.calls[len(r.z.calls)-1]
		return c.tool == "job_wait" && c.args["busy"] == false
	})
	time.Sleep(60 * time.Millisecond)
	if r.z.count("job_report") != 1 {
		t.Fatal("the same report was sent twice")
	}
}

func TestStaleRunDropsRunAndLoopContinues(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.z.errs["job_report"] = []error{&zenieclient.ToolError{Code: "stale_run", Message: "stale_run: gone"}}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.writeReport("run-aaaa1111", `{"outcome":"no_change","summary":"x"}`)
	waitFor(t, "report", func() bool { return r.z.count("job_report") == 1 })
	before := r.z.count("job_wait")
	waitFor(t, "more waits", func() bool { return r.z.count("job_wait") > before+2 })
	if r.z.count("job_release") != 0 || r.z.count("job_report") != 1 {
		t.Fatal("stale_run must be dropped without retry or release")
	}
}

func TestNetworkErrorRetriesThenReleases(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.z.errs["job_report"] = []error{errors.New("eof"), errors.New("eof"), errors.New("eof")}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.writeReport("run-aaaa1111", `{"outcome":"pr","head_sha":"abc"}`)
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	if n := r.z.count("job_report"); n != 3 {
		t.Fatalf("job_report attempts = %d, want 3", n)
	}
	if rel := r.z.last("job_release"); rel["run_id"] != "run-aaaa1111" || rel["reason"] != "report_failed" {
		t.Fatalf("release = %v", rel)
	}
}

func TestReportIsKeptWhileZenieIsUnreachable(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	eof := errors.New("eof")
	r.z.errs["job_report"] = []error{eof, eof, eof, eof, eof, eof}
	r.z.errs["job_release"] = []error{eof, eof}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.run.setAlive("zenie-run-aaaa1111", false)
	r.writeReport("run-aaaa1111", `{"outcome":"pr","head_sha":"abc"}`)
	waitFor(t, "delivery after the outage", func() bool { return r.z.count("job_report") == 7 })
	waitFor(t, "free", func() bool { s, _, _ := LoadState(r.home); return s.Phase == phaseDone })
	if n := r.z.count("job_release"); n != 2 {
		t.Fatalf("job_release = %d, want 2", n)
	}
}

func TestRunWithAnUnsentReportKeepsItsLeaseAndDeadline(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	failing := make([]error, 100000)
	for i := range failing {
		failing[i] = errors.New("eof")
	}
	r.z.errs["job_report"], r.z.errs["job_release"] = failing, failing
	now := time.Now()
	var offset atomic.Int64
	r.cfg.Now = func() time.Time { return now.Add(time.Duration(offset.Load())) }
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.writeReport("run-aaaa1111", `{"outcome":"pr","head_sha":"abc"}`)
	waitFor(t, "failed release", func() bool { return r.z.count("job_release") > 0 })
	beats := r.z.count("job_heartbeat")
	offset.Store(int64(time.Minute))
	waitFor(t, "heartbeat", func() bool { return r.z.count("job_heartbeat") > beats })
	offset.Store(int64(1000 * time.Hour))
	waitFor(t, "timeout", func() bool { r.run.mu.Lock(); defer r.run.mu.Unlock(); return len(r.run.kills) == 1 })
	waitFor(t, "free", func() bool { s, _, _ := LoadState(r.home); return s.Phase == phaseDone })
}

func TestWaitingJobStartsWhenTheRunEndsDuringBackoff(t *testing.T) {
	r := newRig(t)
	r.cfg.PreflightSleep = time.Hour
	r.z.jobs = []string{newJob, jobB}
	r.start()
	waitFor(t, "both jobs handed over", func() bool { return r.run.nStarts() == 1 && r.z.count("job_wait") > 2 })
	r.z.mu.Lock()
	r.z.errs["job_wait"] = []error{&zenieclient.ToolError{Code: "machine_auth"}}
	r.z.mu.Unlock()
	waitFor(t, "backoff", func() bool { s, _, _ := LoadState(r.home); return !s.Polling })
	r.writeReport("run-aaaa1111", `{"outcome":"pr","head_sha":"abc"}`)
	waitFor(t, "second job starts", func() bool { return r.run.nStarts() == 2 })
}

func TestSessionDiedWithoutReportReleases(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.run.setAlive("zenie-run-aaaa1111", false)
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	if rel := r.z.last("job_release"); rel["reason"] != "session_died" {
		t.Fatalf("release = %v", rel)
	}
}

// job_wait failing fast must not stop the supervision of the run: ErrBackoff is longer than Tick, so nothing else ticks.
func TestRunIsSupervisedWhileJobWaitKeepsFailing(t *testing.T) {
	for name, waitErr := range map[string]error{
		"network":      errors.New("connection refused"),
		"machine_auth": &zenieclient.ToolError{Code: "machine_auth"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.cfg.ErrBackoff, r.cfg.PreflightSleep = time.Hour, time.Hour
			r.z.jobs = []string{newJob}
			failing := make([]error, 100)
			for i := range failing {
				failing[i] = waitErr
			}
			r.z.onCall = func(tool string, _ map[string]any) {
				if tool == "job_wait" {
					r.z.mu.Lock()
					r.z.errs["job_wait"] = failing
					r.z.mu.Unlock()
				}
			}
			r.start()
			waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
			waitFor(t, "heartbeat", func() bool { return r.z.count("job_heartbeat") > 0 })
			r.writeReport("run-aaaa1111", `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
			waitFor(t, "report", func() bool { return r.z.count("job_report") == 1 })
		})
	}
}

func TestTimeoutReleasesAndKills(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{`{"run_id":"run-bbbb2222","repo":"r","ref":"staging","branch":"b/x","prompt":"p","timeout_s":0}`}
	now := time.Now()
	var mu sync.Mutex
	offset := time.Duration(0)
	r.cfg.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now.Add(offset) }
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	mu.Lock()
	offset = (DefaultJobTimeoutS + 1) * time.Second
	mu.Unlock()
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	if rel := r.z.last("job_release"); rel["reason"] != "timeout" {
		t.Fatalf("release = %v", rel)
	}
	if len(r.run.kills) != 1 {
		t.Fatalf("kills = %v", r.run.kills)
	}
}

func TestPreflightMissingToolMakesNoRequest(t *testing.T) {
	r := newRig(t)
	r.cfg.Look = func(b string) (string, error) {
		if b == "tmux" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + b, nil
	}
	r.start()
	waitFor(t, "state", func() bool {
		s, ok, _ := LoadState(r.home)
		return ok && !s.Polling && strings.Contains(s.Reason, "tmux")
	})
	time.Sleep(60 * time.Millisecond)
	if n := r.z.total(); n != 0 {
		t.Fatalf("%d requests without preflight", n)
	}
}

func TestPreflightNeedsMachineAndLogin(t *testing.T) {
	r := newRig(t)
	_ = Remove(r.home)
	r.start()
	waitFor(t, "state", func() bool {
		s, ok, _ := LoadState(r.home)
		return ok && !s.Polling && strings.Contains(s.Reason, "register")
	})
	r.stop()
	if r.z.total() != 0 {
		t.Fatal("requests without machine.json")
	}
	r2 := newRig(t)
	r2.cfg.AuthOK = func() error { return errors.New("loggedIn is false") }
	r2.start()
	waitFor(t, "state", func() bool {
		s, ok, _ := LoadState(r2.home)
		return ok && !s.Polling && strings.Contains(s.Reason, "not logged in")
	})
	if r2.z.total() != 0 {
		t.Fatal("requests without a claude login")
	}
}

func TestAwaitStaysBusyThenFollowupInjectsIntoLiveSession(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	out := filepath.Join(RunDir(r.home, "run-aaaa1111"), "out")
	r.writeReport("run-aaaa1111", `{"outcome":"await","await_id":"aw-1","await":{"kind":"question"}}`)
	waitFor(t, "await report", func() bool { return r.z.count("job_report") == 1 })
	waitFor(t, "await-before", func() bool {
		b, _ := os.ReadFile(filepath.Join(out, "await-before.txt"))
		return strings.Contains(string(b), "aw-1.json")
	})
	// Still busy: the wait that follows is the pinned-only one, and no heartbeat (the job is already reported).
	waitFor(t, "busy wait", func() bool { a := r.z.last("job_wait"); return a != nil && a["busy"] == true })
	time.Sleep(100 * time.Millisecond)
	if r.z.count("job_heartbeat") != 0 {
		t.Fatal("heartbeat while awaiting")
	}
	// The followup: same session still alive.
	r.z.mu.Lock()
	r.z.jobs = append(r.z.jobs, `{"run_id":"run-cccc3333","prev_run_id":"run-aaaa1111","session_id":"sess-1","message":"line1\nline2","backend":"personal"}`)
	r.z.mu.Unlock()
	waitFor(t, "inject", func() bool { r.run.mu.Lock(); defer r.run.mu.Unlock(); return len(r.run.injects) == 1 })
	if r.run.injects[0] != "zenie-run-aaaa1111|line1\nline2" || r.run.nStarts() != 1 {
		t.Fatalf("injects = %v starts = %d", r.run.injects, r.run.nStarts())
	}
	// The followup's own report goes out under the new run id, from the same out dir.
	r.writeReport("run-aaaa1111", `{"outcome":"pr","head_sha":"def","run_id":"run-aaaa1111"}`)
	waitFor(t, "followup report", func() bool { return r.z.count("job_report") == 2 })
	if a := r.z.last("job_report"); a["run_id"] != "run-cccc3333" {
		t.Fatalf("report run_id = %v", a["run_id"])
	}
	if _, ok, _ := LoadRun(r.home, "run-cccc3333"); !ok {
		t.Fatal("followup run has no run.json (a second followup could not find it)")
	}
}

func TestFollowupResumesWhenSessionIsGone(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.writeReport("run-aaaa1111", `{"outcome":"await","await_id":"aw-1","await":{"kind":"question"}}`)
	waitFor(t, "await report", func() bool { return r.z.count("job_report") == 1 })
	r.run.setAlive("zenie-run-aaaa1111", false)
	r.z.mu.Lock()
	r.z.jobs = append(r.z.jobs, `{"run_id":"run-cccc3333","prev_run_id":"run-aaaa1111","session_id":"sess-1","message":"answer"}`)
	r.z.mu.Unlock()
	waitFor(t, "resume", func() bool { return r.run.nStarts() == 2 })
	spec := r.run.starts[1]
	joined := strings.Join(spec.Args, " ")
	if !strings.HasPrefix(joined, "--resume sess-1 --remote-control ") || !strings.Contains(joined, " --settings ") || spec.Dir != r.run.starts[0].Dir || spec.Env["ZNF_TASK_ID"] != "run-cccc3333" || spec.Name != "zenie-run-cccc3333" {
		t.Fatalf("spec = %+v", spec)
	}
	if b, _ := os.ReadFile(spec.PromptFile); string(b) != "answer" {
		t.Fatalf("prompt = %q", b)
	}
	if len(r.run.injects) != 0 {
		t.Fatal("injected into a dead session")
	}
}

func TestWorktreeFailureReleasesJob(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.cfg.Git = failGit{}
	r.start()
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	if r.run.nStarts() != 0 || !strings.HasPrefix(r.z.last("job_release")["reason"].(string), "start_failed") {
		t.Fatalf("starts=%d release=%v", r.run.nStarts(), r.z.last("job_release"))
	}
}

type failGit struct{}

func (failGit) Run(string, ...string) ([]byte, error) { return nil, errors.New("boom") }

func TestExistingOriginBranchIsCheckedOutTracking(t *testing.T) {
	r := newRig(t)
	r.git.have["refs/remotes/origin/sonvt/fix/zen-12-bug"] = true
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	wt := filepath.Join(r.ws, "worktrees", "contact-center-be-wd-1")
	want := "worktree add --track -b sonvt/fix/zen-12-bug " + wt + " origin/sonvt/fix/zen-12-bug"
	for _, c := range r.git.calls {
		if len(c) > 2 && strings.Join(c[1:], " ") == want {
			return
		}
	}
	t.Fatalf("git calls = %v", r.git.calls)
}
