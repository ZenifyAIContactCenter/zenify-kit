package agentseat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const jobB = `{"run_id":"run-bbbb2222","workdir_id":"wd-2","kind":"fix","repo":"contact-center-be","ref":"staging","branch":"sonvt/fix/zen-13-other","prompt":"/znf:fix ZEN-13\nbody","item":{"key":"ZEN-13"}}`

func TestInsertWorktreeLineAfterFirstLine(t *testing.T) {
	got := insertWorktreeLine("/znf:fix ZEN-1\nbody\nmore", "/w/t", "b/x", "/r/main")
	want := "/znf:fix ZEN-1\nWorktree for this job: /w/t (branch b/x). Work only there; never touch the repo's main checkout at /r/main.\nbody\nmore"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if got := insertWorktreeLine("/znf:fix ZEN-1", "/w/t", "b", "/m"); !strings.HasPrefix(got, "/znf:fix ZEN-1\nWorktree for this job: /w/t") {
		t.Fatalf("single line prompt: %q", got)
	}
}

func TestPinnedJobWhileBusyWaitsThenStarts(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.z.mu.Lock()
	r.z.jobs = append(r.z.jobs, jobB)
	r.z.mu.Unlock()
	waitFor(t, "heartbeat of the waiting job", func() bool {
		r.z.mu.Lock()
		defer r.z.mu.Unlock()
		for _, c := range r.z.calls {
			if c.tool == "job_heartbeat" && c.args["run_id"] == "run-bbbb2222" {
				return true
			}
		}
		return false
	})
	if r.run.nStarts() != 1 {
		t.Fatal("a second job started while the first was running")
	}
	s, _, _ := LoadState(r.home)
	if s.RunID != "run-aaaa1111" {
		t.Fatalf("the current run was overwritten: %+v", s)
	}
	if r.z.count("job_release") != 0 {
		t.Fatal("a waiting job was released")
	}
	r.writeReport("run-aaaa1111", `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	waitFor(t, "second job starts", func() bool { return r.run.nStarts() == 2 })
	if r.run.starts[1].Name != "zenie-run-bbbb2222" {
		t.Fatalf("started %+v", r.run.starts[1])
	}
}

func TestPinnedJobWaitingTooLongIsReleasedAsBusy(t *testing.T) {
	r := newRig(t)
	r.cfg.PendingMax = 60 * time.Millisecond
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.z.mu.Lock()
	r.z.jobs = append(r.z.jobs, jobB)
	r.z.mu.Unlock()
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	if rel := r.z.last("job_release"); rel["run_id"] != "run-bbbb2222" || rel["reason"] != "busy" {
		t.Fatalf("release = %v", rel)
	}
	if r.run.nStarts() != 1 {
		t.Fatal("the released job started")
	}
}

func TestWorktreeKeyedByWorkdirAndReusedForTheSameChain(t *testing.T) {
	r := newRig(t)
	wt := filepath.Join(r.ws, "worktrees", "contact-center-be-wd-1")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git.branchOf = map[string]string{wt: "sonvt/fix/zen-12-bug"}
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	for _, c := range r.git.calls {
		if len(c) > 2 && c[1] == "worktree" && c[2] == "add" {
			t.Fatalf("a worktree of the same chain was added again: %v", c)
		}
	}
	if ri, _, _ := LoadRun(r.home, "run-aaaa1111"); ri.Worktree != wt {
		t.Fatalf("worktree = %q", ri.Worktree)
	}
}

func TestWorktreeDirOfAnotherBranchIsNotReused(t *testing.T) {
	r := newRig(t)
	wt := filepath.Join(r.ws, "worktrees", "contact-center-be-wd-1")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git.branchOf = map[string]string{wt: "someone/else"}
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	reason, _ := r.z.last("job_release")["reason"].(string)
	if r.run.nStarts() != 0 || !strings.HasPrefix(reason, "start_failed") || !strings.Contains(reason, "someone/else") {
		t.Fatalf("starts=%d reason=%q", r.run.nStarts(), reason)
	}
}

func TestExistingLocalBranchIsNotCreatedAgain(t *testing.T) {
	r := newRig(t)
	r.git.have["refs/heads/sonvt/fix/zen-12-bug"] = true
	r.git.have["refs/remotes/origin/sonvt/fix/zen-12-bug"] = true
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	wt := filepath.Join(r.ws, "worktrees", "contact-center-be-wd-1")
	want := "worktree add " + wt + " sonvt/fix/zen-12-bug"
	for _, c := range r.git.calls {
		if len(c) > 2 && strings.Join(c[1:], " ") == want {
			return
		}
	}
	t.Fatalf("git calls = %v", r.git.calls)
}

func TestBranchCheckedOutElsewhereFailsTheStart(t *testing.T) {
	r := newRig(t)
	r.git.have["refs/heads/sonvt/fix/zen-12-bug"] = true
	r.git.wtList = "worktree /repos/main\nHEAD abc\nbranch refs/heads/staging\n\nworktree /elsewhere/wt\nHEAD def\nbranch refs/heads/sonvt/fix/zen-12-bug\n"
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	reason, _ := r.z.last("job_release")["reason"].(string)
	if r.run.nStarts() != 0 || !strings.HasPrefix(reason, "start_failed") || !strings.Contains(reason, "/elsewhere/wt") {
		t.Fatalf("starts=%d reason=%q", r.run.nStarts(), reason)
	}
}

func TestHeartbeatNotOursKillsSession(t *testing.T) {
	r := newRig(t)
	r.z.result["job_heartbeat"] = `{"ok":false}`
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	waitFor(t, "kill", func() bool { r.run.mu.Lock(); defer r.run.mu.Unlock(); return len(r.run.kills) == 1 })
	if r.run.kills[0] != "zenie-run-aaaa1111" {
		t.Fatalf("kills = %v", r.run.kills)
	}
}

func writeRecoverable(t *testing.T, r *rig, phaseReport string) {
	t.Helper()
	rd := RunDir(r.home, "run-aaaa1111")
	out := filepath.Join(rd, "out")
	if err := os.MkdirAll(filepath.Join(rd, "in"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(rd, "in", "job.json"), []byte(newJob+"\n")); err != nil {
		t.Fatal(err)
	}
	ri := RunInfo{RunID: "run-aaaa1111", Worktree: filepath.Join(r.ws, "wt"), Out: out, Tmux: "zenie-run-aaaa1111"}
	if err := SaveRun(r.home, ri); err != nil {
		t.Fatal(err)
	}
	if err := SaveState(r.home, State{Polling: true, RunID: ri.RunID, Tmux: ri.Tmux, Worktree: ri.Worktree, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if phaseReport != "" {
		r.writeReport("run-aaaa1111", phaseReport)
	}
	r.run.setAlive("zenie-run-aaaa1111", true)
}

func TestDaemonStartRecoversALiveSession(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, "")
	r.start()
	waitFor(t, "heartbeat of the recovered run", func() bool { return r.z.count("job_heartbeat") >= 1 })
	if hb := r.z.last("job_heartbeat"); hb["run_id"] != "run-aaaa1111" {
		t.Fatalf("heartbeat = %v", hb)
	}
	waitFor(t, "busy wait", func() bool { a := r.z.last("job_wait"); return a != nil && a["busy"] == true })
	if r.run.nStarts() != 0 || len(r.run.kills) != 0 {
		t.Fatalf("starts=%d kills=%v", r.run.nStarts(), r.run.kills)
	}
	// Its report still goes out.
	r.writeReport("run-aaaa1111", `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	waitFor(t, "report", func() bool { return r.z.count("job_report") == 1 })
}

func TestDaemonStartKillsASessionWhoseLeaseIsGone(t *testing.T) {
	r := newRig(t)
	r.z.result["job_heartbeat"] = `{"ok":false}`
	writeRecoverable(t, r, "")
	r.start()
	waitFor(t, "kill", func() bool { r.run.mu.Lock(); defer r.run.mu.Unlock(); return len(r.run.kills) == 1 })
	if r.run.kills[0] != "zenie-run-aaaa1111" {
		t.Fatalf("kills = %v", r.run.kills)
	}
}

func TestDaemonStartRecoversAnAwaitingRunWithoutHeartbeat(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, `{"outcome":"await","await_id":"aw-1","await":{"kind":"question"}}`)
	markSent(t, r) // the await went out before the restart
	r.start()
	waitFor(t, "busy wait", func() bool { a := r.z.last("job_wait"); return a != nil && a["busy"] == true })
	time.Sleep(120 * time.Millisecond)
	if r.z.count("job_heartbeat") != 0 || len(r.run.kills) != 0 || r.z.count("job_report") != 0 {
		t.Fatalf("heartbeat=%d kills=%v report=%d", r.z.count("job_heartbeat"), r.run.kills, r.z.count("job_report"))
	}
	r.z.mu.Lock()
	r.z.jobs = append(r.z.jobs, `{"run_id":"run-cccc3333","prev_run_id":"run-aaaa1111","session_id":"s","message":"answer"}`)
	r.z.mu.Unlock()
	waitFor(t, "inject", func() bool { r.run.mu.Lock(); defer r.run.mu.Unlock(); return len(r.run.injects) == 1 })
}

func TestSettingsUseTheDaemonAwaitDirAndExistingCaches(t *testing.T) {
	r := newRig(t)
	r.cfg.AwaitDir = filepath.Join(r.home, "zh", "await")
	cache := filepath.Join(r.home, ".npm")
	r.cfg.CacheDirs = func() []string { return []string{cache} }
	r.cfg.Probe = func(string) (string, error) { return "0", nil }
	r.cfg.GOOS = "darwin"
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	b, err := os.ReadFile(filepath.Join(RunDir(r.home, "run-aaaa1111"), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{filepath.Join(r.home, "zh", "await"), cache} {
		if !strings.Contains(string(b), want) {
			t.Errorf("settings lack %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), filepath.Join(r.home, ".zenify", "await")) {
		t.Errorf("settings still carry the hardcoded await dir:\n%s", b)
	}
}

func TestBuildCacheDirsOnlyExisting(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".npm"), 0o755); err != nil {
		t.Fatal(err)
	}
	gocache := filepath.Join(home, "gocache")
	if err := os.MkdirAll(gocache, 0o755); err != nil {
		t.Fatal(err)
	}
	got := buildCacheDirs(home, func(k string) string {
		if k == "GOCACHE" {
			return gocache
		}
		return filepath.Join(home, "missing", k)
	})
	want := []string{filepath.Join(home, ".npm"), gocache}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v want %v", got, want)
	}
}

// markSent writes out/sent.json as the daemon does after it delivered the run's current report.json.
func markSent(t *testing.T, r *rig, outcomes ...string) {
	t.Helper()
	out := filepath.Join(RunDir(r.home, "run-aaaa1111"), "out")
	fi, err := os.Stat(filepath.Join(out, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(out, "sent.json"), []byte(`{"mark":"`+reportMark(fi)+`","outcomes":[`+strings.Join(quoted(outcomes), ",")+`]}`)); err != nil {
		t.Fatal(err)
	}
}

func quoted(l []string) []string {
	var o []string
	for _, v := range l {
		o = append(o, `"`+v+`"`)
	}
	return o
}

func TestRecoverSendsAnAwaitWrittenButNotYetSent(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, `{"outcome":"await","await_id":"aw-1","await":{"kind":"question"}}`)
	r.start()
	waitFor(t, "the await is sent", func() bool { return r.z.count("job_report") == 1 })
	if rep := r.z.last("job_report"); rep["run_id"] != "run-aaaa1111" {
		t.Fatalf("report = %v", rep)
	}
}

func TestRecoverDoesNotResendADeliveredReport(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	markSent(t, r, "pr")
	r.start()
	waitFor(t, "polling", func() bool { return r.z.last("job_wait") != nil })
	time.Sleep(120 * time.Millisecond)
	if r.z.count("job_report") != 0 || r.z.count("job_heartbeat") != 0 || len(r.run.kills) != 0 {
		t.Fatalf("report=%d heartbeat=%d kills=%v", r.z.count("job_report"), r.z.count("job_heartbeat"), r.run.kills)
	}
}

func TestRecoverSkipsADoneRun(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, "")
	s, _, _ := LoadState(r.home)
	s.Phase = phaseDone
	if err := SaveState(r.home, s); err != nil {
		t.Fatal(err)
	}
	r.start()
	waitFor(t, "polling", func() bool { return r.z.last("job_wait") != nil })
	time.Sleep(120 * time.Millisecond)
	if r.z.count("job_heartbeat") != 0 {
		t.Fatal("a done run was recovered")
	}
}

func TestPreflightFailureKeepsTheRecoverableRunInState(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, "")
	s, _, _ := LoadState(r.home)
	s.Phase = phaseRunning
	_ = SaveState(r.home, s)
	r.cfg.Look = func(string) (string, error) { return "", errors.New("missing") }
	r.start()
	waitFor(t, "preflight reason", func() bool { s, _, _ := LoadState(r.home); return s.Reason != "" })
	s, _, _ = LoadState(r.home)
	if s.RunID != "run-aaaa1111" || s.Phase != phaseRunning {
		t.Fatalf("state = %+v", s)
	}
}

func TestStatePersistsThePhase(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { s, _, _ := LoadState(r.home); return s.RunID == "run-aaaa1111" && s.Phase == phaseRunning })
	r.writeReport("run-aaaa1111", `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	waitFor(t, "done", func() bool { s, _, _ := LoadState(r.home); return s.Phase == phaseDone && s.RunID == "run-aaaa1111" })
	if sm := loadSent(filepath.Join(RunDir(r.home, "run-aaaa1111"), "out")); len(sm.Outcomes) != 1 || sm.Outcomes[0] != "pr" || sm.Mark == "" {
		t.Fatalf("sent = %+v", sm)
	}
}

func TestResumedFollowupCarriesEveryRunInfoField(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, "")
	prev, _, _ := LoadRun(r.home, "run-aaaa1111")
	prev.MainCheckout, prev.Branch, prev.Workspace, prev.GitCommonDir = "/repos/main", "sonvt/fix/zen-12-bug", r.ws, "/repos/main/.git"
	if err := os.MkdirAll(prev.Worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveRun(r.home, prev); err != nil {
		t.Fatal(err)
	}
	r.run.setAlive("zenie-run-aaaa1111", false) // dead: the followup resumes
	s := State{Polling: true, RunID: prev.RunID, Phase: phaseDone, UpdatedAt: time.Now()}
	_ = SaveState(r.home, s)
	_ = writeFile(filepath.Join(prev.Out, "sent.json"), []byte(`{"outcomes":["pr"]}`))
	r.z.jobs = []string{`{"run_id":"run-cccc3333","prev_run_id":"run-aaaa1111","session_id":"sess","message":"answer"}`}
	r.start()
	waitFor(t, "resume", func() bool { return r.run.nStarts() == 1 })
	got, ok, _ := LoadRun(r.home, "run-cccc3333")
	if !ok || got.MainCheckout != prev.MainCheckout || got.Branch != prev.Branch || got.Workspace != prev.Workspace || got.Worktree != prev.Worktree {
		t.Fatalf("followup run = %+v", got)
	}
	if sm := loadSent(got.Out); len(sm.Outcomes) != 1 || sm.Outcomes[0] != "pr" {
		t.Fatalf("history lost: %+v", sm)
	}
}
