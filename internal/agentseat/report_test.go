package agentseat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ghp = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"

type fixture struct {
	out, await, transcript string
	pr                     *PRInfo
	head                   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	d := t.TempDir()
	f := &fixture{out: filepath.Join(d, "out"), await: filepath.Join(d, "await"), transcript: filepath.Join(d, "t.jsonl"), head: "aaa111"}
	for _, p := range []string{f.out, f.await} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fixture) write(t *testing.T, path string, v any) {
	t.Helper()
	b, ok := v.([]byte)
	if s, isStr := v.(string); isStr {
		b, ok = []byte(s), true
	}
	if !ok {
		var err error
		if b, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) input() ReportInput {
	return ReportInput{
		RunID: "run1", SessionID: "sess-1", TranscriptPath: f.transcript, Cwd: "/wt", OutDir: f.out, AwaitDir: f.await, KitVersion: "v9",
		PR: func(string) (PRInfo, bool, error) {
			if f.pr == nil {
				return PRInfo{}, false, nil
			}
			return *f.pr, true, nil
		},
		Head: func(string) (string, error) { return f.head, nil },
	}
}

func build(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	rep, err := BuildReport(f.input())
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestReportNoneWhenNothingHappened(t *testing.T) {
	f := newFixture(t)
	rep := build(t, f)
	if rep["outcome"] != "none" || rep["run_id"] != "run1" || rep["session_id"] != "sess-1" {
		t.Fatalf("rep = %v", rep)
	}
}

func TestReportAwaitNewRecordOnly(t *testing.T) {
	f := newFixture(t)
	f.write(t, filepath.Join(f.await, "old.json"), map[string]any{"id": "old", "kind": "question", "summary": "old", "created_at": "2026-12-11T01:00:00Z"})
	f.write(t, filepath.Join(f.out, "await-before.txt"), "old.json\n")
	f.write(t, filepath.Join(f.await, "other.json"), map[string]any{"id": "other", "kind": "approve", "summary": "other run", "task": "run2", "created_at": "2026-12-11T03:00:00Z"})
	f.write(t, filepath.Join(f.await, "new.json"), map[string]any{
		"id": "new", "kind": "question", "summary": "pick one " + ghp, "command": "", "files": []string{"/a"}, "task": "run1", "created_at": "2026-12-11T02:00:00Z",
		"questions": []any{map[string]any{
			"text": "which?", "audience": "technical", "situation": "s", "recommended": 1, "default_if_silent": nil,
			"options": []any{
				map[string]any{"label": "A", "detail": strings.Repeat("d", 300), "consequence": "c"},
				map[string]any{"label": "B", "detail": "d", "consequence": "c"},
				"C", "D", "E",
			},
		}},
	})
	rep := build(t, f)
	if rep["outcome"] != "await" || rep["await_id"] != "new" {
		t.Fatalf("rep = %v", rep)
	}
	aw := rep["await"].(map[string]any)
	if aw["summary"] != "pick one [redacted]" || aw["truncated"] != true {
		t.Fatalf("await = %v", aw)
	}
	q := aw["questions"].([]any)[0].(map[string]any)
	opts := q["options"].([]any)
	if len(opts) != 4 || len(opts[0].(map[string]any)["detail"].(string)) != 200 || q["recommended"] != 1 || q["default_if_silent"] != nil {
		t.Fatalf("question = %v", q)
	}
	// Once the daemon lists the record in await-before.txt, the turn has no await.
	f.write(t, filepath.Join(f.out, "await-before.txt"), "old.json\nnew.json\n")
	if rep := build(t, f); rep["outcome"] != "none" {
		t.Fatalf("after marking: %v", rep)
	}
}

func TestReportPRWithSummary(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 41, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/contact-center-be/pull/41"}
	f.write(t, filepath.Join(f.out, "summary.json"), map[string]any{"cause": strings.Repeat("c", 1500), "fix": "fix " + ghp})
	rep := build(t, f)
	if rep["outcome"] != "pr" || rep["repo"] != "contact-center-be" || rep["pr_number"] != 41 || rep["head_sha"] != "aaa111" {
		t.Fatalf("rep = %v", rep)
	}
	s := rep["summary"].(map[string]any)
	if len(s["cause"].(string)) != 1000 || s["fix"] != "fix [redacted]" {
		t.Fatalf("summary = %v", s)
	}
	// No summary.json: the pr report has no summary key.
	_ = os.Remove(filepath.Join(f.out, "summary.json"))
	if _, has := build(t, f)["summary"]; has {
		t.Fatal("summary without a file")
	}
}

func TestReportMovedWhenHeadDiffers(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 7, HeadSHA: "bbb222", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/7"}
	rep := build(t, f)
	if rep["outcome"] != "moved" || rep["head_sha"] != "bbb222" || rep["repo"] != "zenie" {
		t.Fatalf("rep = %v", rep)
	}
	if _, has := rep["summary"]; has {
		t.Fatal("moved carries no summary")
	}
}

func TestReportNoChange(t *testing.T) {
	f := newFixture(t)
	commit := strings.Repeat("a", 40)
	f.write(t, filepath.Join(f.out, "no-change.json"), map[string]any{"summary": "already fixed " + ghp, "evidence": map[string]any{"kind": "fixed_in_release", "repo": "zenie", "commit": commit, "tag": "v1"}})
	rep := build(t, f)
	if rep["outcome"] != "no_change" || rep["summary"] != "already fixed [redacted]" {
		t.Fatalf("rep = %v", rep)
	}
	if ev := rep["evidence"].(map[string]any); ev["commit"] != commit || ev["kind"] != "fixed_in_release" {
		t.Fatalf("evidence = %v", ev)
	}
	f.write(t, filepath.Join(f.out, "no-change.json"), map[string]any{"summary": "  "})
	if rep := build(t, f); rep["outcome"] != "none" {
		t.Fatalf("blank summary: %v", rep)
	}
}

func TestReportSeatLimitFromTranscript(t *testing.T) {
	f := newFixture(t)
	b, err := os.ReadFile("testdata/seat-limit-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, f.transcript, b)
	rep := build(t, f)
	if rep["outcome"] != "seat_limit" || rep["reset_at"] != "2026-10-29T19:00:00.000Z" {
		t.Fatalf("rep = %v", rep)
	}
	// A real assistant message after the limit: the limit was an earlier turn's.
	more := string(b) + `{"type":"assistant","message":{"id":"m1","model":"claude-x","usage":{"input_tokens":3,"output_tokens":4}}}` + "\n"
	f.write(t, f.transcript, more)
	if rep := build(t, f); rep["outcome"] != "none" {
		t.Fatalf("limit before a later turn: %v", rep)
	}
	// TranscriptFrom skips what earlier turns wrote.
	in := f.input()
	in.TranscriptFrom = int64(len(more))
	if rep, _ := BuildReport(in); rep["outcome"] != "none" {
		t.Fatalf("from end: %v", rep)
	}
	f.write(t, f.transcript, b)
	in.TranscriptFrom = 0
	if rep, _ := BuildReport(in); rep["outcome"] != "seat_limit" {
		t.Fatalf("from 0: %v", rep)
	}
}

func TestReportPrecedenceAwaitOverPR(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 1, HeadSHA: "aaa111", URL: "https://github.com/o/r/pull/1"}
	f.write(t, filepath.Join(f.await, "a.json"), map[string]any{"id": "a", "kind": "needs-human", "summary": "stuck", "created_at": "2026-12-11T01:00:00Z"})
	if rep := build(t, f); rep["outcome"] != "await" {
		t.Fatalf("rep = %v", rep)
	}
}

func TestReportMetaFromTranscript(t *testing.T) {
	f := newFixture(t)
	lines := []string{
		`{"type":"user","version":"2.1.340","message":{"role":"user"}}`,
		`{"type":"assistant","version":"2.1.340","message":{"id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":20}}}`,
		`{"type":"assistant","message":{"id":"m1","model":"claude-opus","usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"assistant","isSidechain":true,"message":{"id":"m2","model":"other","usage":{"input_tokens":99,"output_tokens":99}}}`,
		`{"type":"assistant","message":{"id":"m3","model":"<synthetic>","usage":{"input_tokens":99,"output_tokens":99}}}`,
		`{"type":"assistant","message":{"id":"m4","model":"claude-opus","usage":{"input_tokens":1,"output_tokens":2}}}`,
	}
	f.write(t, f.transcript, strings.Join(lines, "\n")+"\n")
	m := build(t, f)["meta"].(map[string]any)
	if m["claude_version"] != "2.1.340" || m["kit_version"] != "v9" || m["model"] != "claude-opus" || m["tokens"] != int64(18) || m["cache_tokens"] != int64(120) {
		t.Fatalf("meta = %v", m)
	}
}

func TestRedact(t *testing.T) {
	// Split so secret-scan does not take the fixture for a real token; the runtime value is a whole JWT.
	jwt := "eyJhbGciOiJIUzI1NiJ9" + "." + "eyJzdWIiOiIxMjM0NTY3ODkwIn0" + "." + "abcDEF_-123"
	in := "a " + ghp + " b sk-ant-abcdefghijklmnopqrstuvwx c sk-abcdefghijklmnopqrstuvwx d " + jwt + " e github_pat_abcdefghijklmnopqrstuvwxyz f verbatim-secret-1"
	got := Redact(in, []string{"verbatim-secret-1", "short"})
	for _, leak := range []string{"ghp_", "sk-", "eyJ", "github_pat_", "verbatim-secret"} {
		if strings.Contains(got, leak) {
			t.Fatalf("%q left in %q", leak, got)
		}
	}
	if !strings.HasPrefix(got, "a [redacted] b") {
		t.Fatalf("got %q", got)
	}
}

func TestWriteReportAtomic(t *testing.T) {
	d := t.TempDir()
	if err := WriteReport(d, map[string]any{"outcome": "none"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(d, "report.json"))
	if err != nil || !strings.Contains(string(b), `"outcome":"none"`) {
		t.Fatalf("b=%q err=%v", b, err)
	}
	ents, _ := os.ReadDir(d)
	if len(ents) != 1 {
		t.Fatalf("leftover temp files: %v", ents)
	}
}

func TestReportNoChangeWinsOverAnExistingPRHead(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 41, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/41"}
	f.write(t, filepath.Join(f.out, "no-change.json"), map[string]any{"summary": "nothing to do"})
	in := f.input()
	in.HeadBefore = "aaa111" // the worktree's head did not move this run
	rep, err := BuildReport(in)
	if err != nil || rep["outcome"] != "no_change" {
		t.Fatalf("rep = %v err=%v", rep, err)
	}
	// A commit made this run: the PR outcome is real, no-change.json is stale.
	in.HeadBefore = "000000"
	if rep, _ = BuildReport(in); rep["outcome"] != "pr" {
		t.Fatalf("rep = %v", rep)
	}
	// Without a recorded head the PR keeps winning, as before.
	in.HeadBefore = ""
	if rep, _ = BuildReport(in); rep["outcome"] != "pr" {
		t.Fatalf("rep = %v", rep)
	}
}

func TestReportCarriesAssumptionsSecurityTriedAndPRs(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 41, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/41"}
	var asm []map[string]string
	for i := 0; i < 7; i++ {
		asm = append(asm, map[string]string{"question": "q" + ghp, "chosen": strings.Repeat("c", 400), "why": "w"})
	}
	asm = append(asm, map[string]string{"question": "no why"}) // malformed entries are dropped
	f.write(t, filepath.Join(f.out, "assumptions.json"), asm)
	f.write(t, filepath.Join(f.out, "security.json"), []map[string]string{{"title": strings.Repeat("t", 100), "detail": "d", "fix": "f"}})
	f.write(t, filepath.Join(f.out, "prs.json"), []map[string]any{
		{"repo": "zenie", "pr": 2, "order": 2}, {"repo": "contact-center-be", "pr": 1, "order": 1}, {"repo": "zenie", "pr": 2, "order": 3}, {"repo": "bad repo", "pr": 1, "order": 1}, {"repo": "zenie", "pr": 0, "order": 1},
	})
	in := f.input()
	rep, err := BuildReport(in)
	if err != nil {
		t.Fatal(err)
	}
	a := rep["assumptions"].([]map[string]string)
	if len(a) != 5 || a[0]["question"] != "q[redacted]" || len(a[0]["chosen"]) != 300 {
		t.Fatalf("assumptions = %v", a)
	}
	if s := rep["security"].([]map[string]string); len(s) != 1 || len(s[0]["title"]) != 80 {
		t.Fatalf("security = %v", rep["security"])
	}
	prs := rep["prs"].([]map[string]any)
	if len(prs) != 2 || prs[0]["repo"] != "contact-center-be" || prs[1]["pr"] != 2 {
		t.Fatalf("prs = %v", prs)
	}
	// tried belongs to a needs-human await only.
	f.write(t, filepath.Join(f.out, "tried.json"), []map[string]string{{"what": "w", "evidence": "e"}})
	if _, has := rep["tried"]; has {
		t.Fatal("tried on a pr")
	}
	f.write(t, filepath.Join(f.await, "a1.json"), map[string]any{"id": "a1", "kind": "needs-human", "summary": "s", "created_at": "2026-12-11T01:00:00Z"})
	rep, _ = BuildReport(f.input())
	if rep["outcome"] != "await" || len(rep["tried"].([]map[string]string)) != 1 {
		t.Fatalf("rep = %v", rep)
	}
	if _, has := rep["prs"]; has {
		t.Fatal("prs on an await")
	}
	f.write(t, filepath.Join(f.out, "tried.json"), `{"not":"a list"}`)
	if rep, _ = BuildReport(f.input()); rep["tried_invalid"] != true {
		t.Fatalf("rep = %v", rep)
	}
}

func TestReportCarriesContestedOnPRAndAwait(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 41, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/41"}
	var cs []map[string]any
	for i := 0; i < 22; i++ {
		cs = append(cs, map[string]any{"title": strings.Repeat("t", 250) + ghp, "reason": strings.Repeat("r", 600)})
	}
	cs = append(cs, map[string]any{"title": "no reason"})
	f.write(t, filepath.Join(f.out, "contested.json"), cs)
	rep := build(t, f)
	got, _ := rep["contested"].([]map[string]string)
	if rep["outcome"] != "pr" || len(got) != 20 || len(got[0]["title"]) != 200 || len(got[0]["reason"]) != 500 {
		t.Fatalf("pr contested = %v", rep)
	}
	// moved never carries contested
	f.head = "bbb222"
	if rep := build(t, f); rep["outcome"] != "moved" || rep["contested"] != nil {
		t.Fatalf("moved = %v", rep)
	}
	// secrets are redacted before the cut
	f.head = "aaa111"
	f.write(t, filepath.Join(f.out, "contested.json"), []map[string]any{{"title": strings.Repeat("t", 190) + ghp, "reason": "r"}})
	if c := build(t, f)["contested"].([]map[string]string); strings.Contains(c[0]["title"], "ghp_") {
		t.Fatalf("title = %q", c[0]["title"])
	}
	// an empty list is carried as an empty list; a non-array file is not
	f.write(t, filepath.Join(f.out, "contested.json"), []any{})
	if c, ok := build(t, f)["contested"].([]map[string]string); !ok || len(c) != 0 {
		t.Fatalf("empty = %v", c)
	}
	f.write(t, filepath.Join(f.out, "contested.json"), `{"a":1}`)
	if _, ok := build(t, f)["contested"]; ok {
		t.Fatal("non-array contested carried")
	}

	f.write(t, filepath.Join(f.out, "contested.json"), []map[string]any{{"title": "T", "reason": "R"}})
	f.write(t, filepath.Join(f.out, "contested-scenario.json"), []map[string]any{{"ac": 3, "reason": "why " + ghp}, {"ac": 0, "reason": "x"}, {"ac": "2", "reason": "x"}})
	f.write(t, filepath.Join(f.await, "a.json"), map[string]any{"id": "a", "kind": "question", "summary": "s", "task": "run1", "created_at": "2026-12-11T02:00:00Z"})
	rep = build(t, f)
	sc, _ := rep["contested_scenario"].([]map[string]any)
	if rep["outcome"] != "await" || len(rep["contested"].([]map[string]string)) != 1 || len(sc) != 1 || sc[0]["ac"] != 3 || strings.Contains(sc[0]["reason"].(string), "ghp_") {
		t.Fatalf("await = %v", rep)
	}
}

func TestReportNoChangeDoesNotOverrideAPRThisRunAlreadyReported(t *testing.T) {
	f := newFixture(t)
	f.pr = &PRInfo{Number: 41, HeadSHA: "aaa111", URL: "https://github.com/ZenifyAIContactCenter/zenie/pull/41"}
	f.write(t, filepath.Join(f.out, "no-change.json"), map[string]any{"summary": "nothing more to do"})
	in := f.input()
	in.HeadBefore = "aaa111"
	if rep, _ := BuildReport(in); rep["outcome"] != "no_change" {
		t.Fatalf("without history: %v", rep["outcome"])
	}
	f.write(t, filepath.Join(f.out, "sent.json"), `{"mark":"m","outcomes":["pr"]}`)
	if rep, _ := BuildReport(in); rep["outcome"] != "pr" {
		t.Fatalf("a pr this run reported earlier was overridden: %v", rep["outcome"])
	}
}
