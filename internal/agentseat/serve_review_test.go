package agentseat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecoverSendsTheReportOfASessionThatEndedWhileTheDaemonWasDown(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	r.run.setAlive("zenie-run-aaaa1111", false)
	r.start()
	waitFor(t, "the unsent report goes out", func() bool { return r.z.count("job_report") == 1 })
	if rep := r.z.last("job_report"); rep["run_id"] != "run-aaaa1111" {
		t.Fatalf("report = %v", rep)
	}
	if r.z.count("job_release") != 0 {
		t.Fatal("released a job whose report was sent")
	}
}

func TestRecoverReleasesTheJobOfADeadSessionWithoutAReport(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, "")
	r.run.setAlive("zenie-run-aaaa1111", false)
	r.start()
	waitFor(t, "release", func() bool { return r.z.count("job_release") == 1 })
	if rel := r.z.last("job_release"); rel["run_id"] != "run-aaaa1111" || rel["reason"] != "session_died" {
		t.Fatalf("release = %v", rel)
	}
	if r.z.count("job_heartbeat") != 0 {
		t.Fatal("heartbeat for a dead session")
	}
}

func TestInjectedFollowupPersistsItsJobForRecover(t *testing.T) {
	r := newRig(t)
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	r.writeReport("run-aaaa1111", `{"outcome":"await","await_id":"aw-1","await":{"kind":"question"}}`)
	waitFor(t, "await report", func() bool { return r.z.count("job_report") == 1 })
	body := `{"run_id":"run-cccc3333","prev_run_id":"run-aaaa1111","session_id":"sess-1","message":"go","timeout_s":77}`
	r.z.mu.Lock()
	r.z.jobs = append(r.z.jobs, body)
	r.z.mu.Unlock()
	waitFor(t, "inject", func() bool { r.run.mu.Lock(); defer r.run.mu.Unlock(); return len(r.run.injects) == 1 })
	b, err := os.ReadFile(filepath.Join(RunDir(r.home, "run-cccc3333"), "in", "job.json"))
	if err != nil || !strings.Contains(string(b), `"timeout_s":77`) {
		t.Fatalf("in/job.json = %q err = %v", b, err)
	}
}

func TestFailingPreflightStillSupervisesTheCurrentRun(t *testing.T) {
	r := newRig(t)
	var broken atomic.Bool
	r.cfg.Look = func(string) (string, error) {
		if broken.Load() {
			return "", errors.New("missing")
		}
		return "/usr/bin/x", nil
	}
	r.z.jobs = []string{newJob}
	r.start()
	waitFor(t, "start", func() bool { return r.run.nStarts() == 1 })
	broken.Store(true)
	waitFor(t, "preflight reason", func() bool { s, _, _ := LoadState(r.home); return s.Reason != "" })
	n := r.z.count("job_heartbeat")
	waitFor(t, "heartbeats go on", func() bool { return r.z.count("job_heartbeat") > n+1 })
	r.writeReport("run-aaaa1111", `{"outcome":"pr","repo":"contact-center-be","pr_number":7,"head_sha":"abc"}`)
	waitFor(t, "the report goes out", func() bool { return r.z.count("job_report") == 1 })
}

func TestRecoverListsADeliveredAwaitInAwaitBefore(t *testing.T) {
	r := newRig(t)
	writeRecoverable(t, r, `{"outcome":"await","await_id":"aw-1","await":{"kind":"question"}}`)
	markSent(t, r, "await") // sent.json written, the daemon died before await-before.txt got the id
	r.start()
	out := filepath.Join(RunDir(r.home, "run-aaaa1111"), "out")
	waitFor(t, "await-before", func() bool {
		b, _ := os.ReadFile(filepath.Join(out, "await-before.txt"))
		return strings.Contains(string(b), "aw-1.json")
	})
	time.Sleep(30 * time.Millisecond)
	b, _ := os.ReadFile(filepath.Join(out, "await-before.txt"))
	if strings.Count(string(b), "aw-1.json") != 1 {
		t.Fatalf("await-before = %q", b)
	}
}
