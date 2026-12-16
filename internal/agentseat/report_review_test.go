package agentseat

import (
	"os"
	"testing"
)

func TestReportSeatLimitWinsOverAPRThatExistedBeforeTheRun(t *testing.T) {
	f := newFixture(t)
	b, err := os.ReadFile("testdata/seat-limit-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, f.transcript, b)
	f.head = "aaa111"
	f.pr = &PRInfo{Number: 7, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/7"}
	in := f.input()
	in.HeadBefore = "aaa111" // the run began at the PR's head and pushed nothing
	rep, err := BuildReport(in)
	if err != nil || rep["outcome"] != "seat_limit" {
		t.Fatalf("rep = %v err = %v", rep, err)
	}
	// A run that pushed a new head before the limit keeps its pr.
	in.HeadBefore = "old000"
	if rep, _ := BuildReport(in); rep["outcome"] != "pr" {
		t.Fatalf("pushed then limit: %v", rep)
	}
}

func TestReportLocalCommitAheadOfThePRIsNotMoved(t *testing.T) {
	f := newFixture(t)
	f.head = "bbb222"
	f.pr = &PRInfo{Number: 7, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/7"}
	in := f.input()
	in.Ahead = func(_, prHead string) bool { return prHead == "aaa111" }
	if rep, _ := BuildReport(in); rep["outcome"] != "none" {
		t.Fatalf("committed, not pushed: %v", rep)
	}
	in.Ahead = func(string, string) bool { return false }
	if rep, _ := BuildReport(in); rep["outcome"] != "moved" {
		t.Fatalf("pushed by someone else: %v", rep)
	}
}
