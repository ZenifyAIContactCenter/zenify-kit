package agentseat

import (
	"os"
	"path/filepath"
	"testing"
)

// liveFollowupRig returns a daemon whose previous run's tmux session is alive.
func liveFollowupRig(t *testing.T) (*rig, *Daemon, Job) {
	t.Helper()
	r := newRig(t)
	prevOut := filepath.Join(RunDir(r.home, "run-aaaa1111"), "out")
	if err := os.MkdirAll(prevOut, 0o700); err != nil {
		t.Fatal(err)
	}
	prev := RunInfo{RunID: "run-aaaa1111", Worktree: filepath.Join(r.ws, "wt"), Out: prevOut, Tmux: "zenie-run-aaaa1111"}
	if err := SaveRun(r.home, prev); err != nil {
		t.Fatal(err)
	}
	r.run.setAlive(prev.Tmux, true)
	j := Job{RunID: "run-cccc3333", PrevRunID: "run-aaaa1111", SessionID: "sess-1", Message: "go on", Raw: []byte(`{"run_id":"run-cccc3333"}`)}
	return r, NewDaemon(r.cfg), j
}

func TestFollowupJobFileWriteFailureDoesNotInject(t *testing.T) {
	r, d, j := liveFollowupRig(t)
	rd := RunDir(r.home, j.RunID)
	if err := os.MkdirAll(rd, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rd, "in"), []byte("x"), 0o600); err != nil { // "in" is a file
		t.Fatal(err)
	}
	if err := d.startFollowup(j); err == nil {
		t.Fatal("startFollowup returned nil though in/job.json could not be written")
	}
	r.run.mu.Lock()
	defer r.run.mu.Unlock()
	if len(r.run.injects) != 0 {
		t.Fatalf("message injected anyway: %v", r.run.injects)
	}
}

func TestFollowupSaveRunFailureAfterInjectStillTracksTheRun(t *testing.T) {
	r, d, j := liveFollowupRig(t)
	if err := os.MkdirAll(filepath.Join(RunDir(r.home, j.RunID), "run.json"), 0o700); err != nil { // run.json is a dir
		t.Fatal(err)
	}
	if err := d.startFollowup(j); err != nil {
		t.Fatalf("startFollowup = %v, want nil: the session already has the message", err)
	}
	r.run.mu.Lock()
	n := len(r.run.injects)
	r.run.mu.Unlock()
	if n != 1 {
		t.Fatalf("injects = %d, want 1", n)
	}
	if d.cur == nil || d.cur.job.RunID != j.RunID {
		t.Fatalf("d.cur = %+v, want the followup run", d.cur)
	}
}

func seatLimitPR(t *testing.T, prHead string) map[string]any {
	t.Helper()
	f := newFixture(t)
	b, err := os.ReadFile("testdata/seat-limit-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, f.transcript, b)
	f.write(t, filepath.Join(f.out, "sent.json"), `{"outcomes":["pr"]}`)
	f.head = prHead
	f.pr = &PRInfo{Number: 7, HeadSHA: prHead, URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/7"}
	in := f.input()
	in.HeadBefore = "A"
	rep, err := BuildReport(in)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestReportNewPushThisTurnIsPRNotSeatLimitEvenAfterEarlierPR(t *testing.T) {
	rep := seatLimitPR(t, "B")
	if rep["outcome"] != "pr" || rep["head_sha"] != "B" {
		t.Fatalf("rep = %v", rep)
	}
}

func TestReportNothingPushedThisTurnIsSeatLimitAfterEarlierPR(t *testing.T) {
	rep := seatLimitPR(t, "A")
	if rep["outcome"] != "seat_limit" {
		t.Fatalf("rep = %v", rep)
	}
}
