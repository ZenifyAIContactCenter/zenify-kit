package agentseat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Field limits, as zenie's agent-report.mjs and its result validator apply them.
const (
	maxSummary   = 1000
	maxQuestions = 5
	maxOptions   = 4
	maxSituation = 600
	maxDetail    = 200
	maxMeta      = 200
	maxAwaitFile = 1 << 20
)

// PRInfo is the pull request of the worktree's current branch.
type PRInfo struct {
	Number  int
	HeadSHA string
	URL     string
}

// ReportInput is everything BuildReport reads. PR and Head are the side effects
// (gh, git) a test replaces.
type ReportInput struct {
	RunID          string
	SessionID      string
	TranscriptPath string
	// TranscriptFrom is the byte size of the transcript at the end of the previous
	// turn: what earlier turns wrote is skipped for tokens and the seat limit. A
	// mark past the end reads all of it.
	TranscriptFrom int64
	Cwd            string
	// HeadBefore is the worktree's head when the turn began ($ZNF_OUT/head-before.txt); empty when not recorded.
	HeadBefore string
	// OutDir is $ZNF_OUT: summary.json, no-change.json, await-before.txt are read from it.
	OutDir string
	// AwaitDir is where `zenify await` writes its records.
	AwaitDir   string
	KitVersion string
	// Secrets are values redacted verbatim, besides the credential patterns.
	Secrets []string
	// PR returns the open PR of the branch checked out in dir; ok is false when there is none.
	PR func(dir string) (pr PRInfo, ok bool, err error)
	// Head returns the commit checked out in dir.
	Head func(dir string) (string, error)
	// Ahead reports whether prHead is an ancestor of the commit checked out in dir, i.e. the run committed on top of the
	// PR and has not pushed yet. nil: never ahead.
	Ahead func(dir, prHead string) bool
}

var redactPatterns = []*regexp.Regexp{
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`),
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`),
}

// minSecret: shorter values would redact ordinary words.
const minSecret = 8

// Redact replaces each verbatim secret, then each credential pattern, with [redacted].
func Redact(s string, secrets []string) string {
	for _, v := range secrets {
		if v = strings.TrimSpace(v); len(v) >= minSecret {
			s = strings.ReplaceAll(s, v, "[redacted]")
		}
	}
	for _, re := range redactPatterns {
		s = re.ReplaceAllString(s, "[redacted]")
	}
	return s
}

// cut keeps the first n code points.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// BuildReport decides what this turn ended in and returns it in the shape zenie
// validates as result.json. Order: await, pr or moved, no_change, seat_limit;
// a turn that ended in none of them is {"outcome":"none"} (FR-4.8: the daemon
// sends nothing for it). Every report carries run_id and session_id.
func BuildReport(in ReportInput) (map[string]any, error) {
	red := func(s string) string { return Redact(s, in.Secrets) }
	rep, err := outcome(in, red)
	if err != nil {
		return nil, err
	}
	rep["run_id"] = in.RunID
	addNotes(in, rep, red)
	if in.SessionID != "" {
		rep["session_id"] = in.SessionID
	}
	if m := runMeta(in, red); m != nil {
		rep["meta"] = m
	}
	return rep, nil
}

func outcome(in ReportInput, red func(string) string) (map[string]any, error) {
	if rep, err := newAwait(in, red); err != nil || rep != nil {
		return rep, err
	}
	nc := noChange(in, red)
	// A PR whose head is where the run began only shows a PR existed; the run's own no-change verdict wins.
	// Unless this run already reported a pr or moved in an earlier turn: that PR is its own.
	if nc != nil && in.HeadBefore != "" && in.Head != nil && !sentHas(in.OutDir, "pr", "moved") {
		if head, err := in.Head(in.Cwd); err == nil && strings.TrimSpace(head) == strings.TrimSpace(in.HeadBefore) {
			return nc, nil
		}
	}
	if rep, err := prOutcome(in, red); err != nil || rep != nil {
		// As agent-report.mjs: a PR that existed before the run (this chain already reported it, or the run began at its
		// head) shows nothing done, so the usage limit the run hit is what it ended in.
		// The head this turn began at decides when it is known; only without it does an earlier pr/moved of the chain count.
		unchanged := sentHas(in.OutDir, "pr", "moved")
		if in.HeadBefore != "" {
			unchanged = rep["head_sha"] == strings.TrimSpace(in.HeadBefore)
		}
		if rep != nil && err == nil && (rep["outcome"] == "pr" || rep["outcome"] == "moved") && unchanged {
			if lim := seatLimit(in); lim != nil {
				return lim, nil
			}
		}
		return rep, err
	}
	if nc != nil {
		return nc, nil
	}
	if rep := seatLimit(in); rep != nil {
		return rep, nil
	}
	return map[string]any{"outcome": "none"}, nil
}

// addNotes adds what the run recorded beside its outcome, as agent-report.mjs does: assumptions with a pr, await or
// no_change, security findings with those and failed, tried with a needs-human await, prs with a pr.
func addNotes(in ReportInput, rep map[string]any, red func(string) string) {
	oc, _ := rep["outcome"].(string)
	if oc == "pr" || oc == "await" || oc == "no_change" {
		if l := noteList(filepath.Join(in.OutDir, "assumptions.json"), []string{"question", "chosen", "why"}, 5, "", red); l != nil {
			rep["assumptions"] = l
		}
	}
	if oc == "pr" || oc == "await" || oc == "no_change" || oc == "failed" {
		if l := noteList(filepath.Join(in.OutDir, "security.json"), []string{"title", "detail", "fix"}, 3, "title", red); l != nil {
			rep["security"] = l
		}
	}
	if aw, _ := rep["await"].(map[string]any); oc == "await" && aw["kind"] == "needs-human" {
		var raw []map[string]any
		path := filepath.Join(in.OutDir, "tried.json")
		if _, err := os.Stat(path); err == nil {
			ok := readSmallJSON(path, &raw) && len(raw) >= 1 && len(raw) <= 8
			var tried []map[string]string
			for _, e := range raw {
				w, ok1 := e["what"].(string)
				ev, ok2 := e["evidence"].(string)
				if !ok1 || !ok2 {
					ok = false
					break
				}
				tried = append(tried, map[string]string{"what": cut(red(w), 300), "evidence": cut(red(ev), 300)})
			}
			if ok {
				rep["tried"] = tried
			} else {
				rep["tried_invalid"] = true
			}
		}
	}
	// As agent-report.mjs: contested rides on a pr (never moved) and on an await; contested_scenario on an await.
	if oc == "pr" || oc == "await" {
		if l, ok := contestedList(in.OutDir, red); ok {
			rep["contested"] = l
		}
	}
	if oc == "await" {
		if l, ok := contestedScenario(in.OutDir, red); ok {
			rep["contested_scenario"] = l
		}
	}
	if oc == "pr" {
		var raw []map[string]any
		if readSmallJSON(filepath.Join(in.OutDir, "prs.json"), &raw) {
			seen := map[string]bool{}
			var list []map[string]any
			for _, e := range raw {
				repo, _ := e["repo"].(string)
				pr, ok1 := intOf(e["pr"])
				order, ok2 := intOf(e["order"])
				if !repoNameRE.MatchString(repo) || !ok1 || pr <= 0 || !ok2 || seen[repo+"#"+strconv.FormatInt(pr, 10)] || len(list) >= 22 {
					continue
				}
				seen[repo+"#"+strconv.FormatInt(pr, 10)] = true
				list = append(list, map[string]any{"repo": repo, "pr": int(pr), "order": int(order)})
			}
			sort.SliceStable(list, func(i, j int) bool { return list[i]["order"].(int) < list[j]["order"].(int) })
			if len(list) > 0 {
				rep["prs"] = list
			}
		}
	}
}

const (
	maxContested = 20
	maxTitle     = 200
	maxReason    = 500
)

// contestedList is $ZNF_OUT/contested.json: findings the run did not fix. ok is false when the file is missing or not
// an array; entries without a string title and reason are dropped; redacted, then cut (agent-report.mjs).
func contestedList(dir string, red func(string) string) ([]map[string]string, bool) {
	var raw []map[string]any
	if !readSmallJSON(filepath.Join(dir, "contested.json"), &raw) {
		return nil, false
	}
	out := []map[string]string{}
	for _, e := range raw {
		t, ok1 := e["title"].(string)
		r, ok2 := e["reason"].(string)
		if !ok1 || !ok2 {
			continue
		}
		if len(out) >= maxContested {
			break
		}
		out = append(out, map[string]string{"title": cut(red(t), maxTitle), "reason": cut(red(r), maxReason)})
	}
	return out, true
}

// contestedScenario is $ZNF_OUT/contested-scenario.json: [{ac, reason}] with ac a positive integer.
func contestedScenario(dir string, red func(string) string) ([]map[string]any, bool) {
	var raw []map[string]any
	if !readSmallJSON(filepath.Join(dir, "contested-scenario.json"), &raw) {
		return nil, false
	}
	out := []map[string]any{}
	for _, e := range raw {
		ac, ok1 := intOf(e["ac"])
		r, ok2 := e["reason"].(string)
		if !ok1 || ac <= 0 || !ok2 {
			continue
		}
		if len(out) >= maxContested {
			break
		}
		out = append(out, map[string]any{"ac": int(ac), "reason": cut(red(r), maxReason)})
	}
	return out, true
}

// noteList reads a list of {keys...: string} objects: at most max, redacted and cut to 300 (titleKey to 80); nil
// when the file is missing, not a list, or has no well-formed entry.
func noteList(path string, keys []string, max int, titleKey string, red func(string) string) []map[string]string {
	var raw []map[string]any
	if !readSmallJSON(path, &raw) {
		return nil
	}
	var list []map[string]string
	for _, e := range raw {
		one := map[string]string{}
		for _, k := range keys {
			v, ok := e[k].(string)
			if !ok {
				break
			}
			n := 300
			if k == titleKey {
				n = 80
			}
			one[k] = cut(red(v), n)
		}
		if len(one) == len(keys) {
			list = append(list, one)
		}
	}
	if len(list) > max {
		list = list[:max]
	}
	return list
}

func readSmallJSON(path string, v any) bool {
	f, err := os.Open(path) //nolint:gosec // G304 -- the run's own out dir or await dir
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxAwaitFile+1))
	if err != nil || len(b) > maxAwaitFile {
		return false
	}
	return json.Unmarshal(b, v) == nil
}

// newAwait is the newest await record this run wrote: not listed in
// await-before.txt and, when it names a task, this run's.
func newAwait(in ReportInput, red func(string) string) (map[string]any, error) {
	before := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(in.OutDir, "await-before.txt")); err == nil { //nolint:gosec // G304 -- the run's own out dir
		for _, n := range strings.Split(string(b), "\n") {
			if n = strings.TrimSpace(n); n != "" {
				before[n] = true
			}
		}
	}
	entries, err := os.ReadDir(in.AwaitDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var best map[string]any
	var bestAt string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".json") || strings.HasPrefix(n, ".") || before[n] {
			continue
		}
		var rec map[string]any
		if !readSmallJSON(filepath.Join(in.AwaitDir, n), &rec) {
			continue
		}
		if id, _ := rec["id"].(string); id == "" {
			continue
		}
		if task, _ := rec["task"].(string); task != "" && task != in.RunID {
			continue
		}
		at, _ := rec["created_at"].(string)
		if best == nil || at >= bestAt {
			best, bestAt = rec, at
		}
	}
	if best == nil {
		return nil, nil
	}
	str := func(k string) string { s, _ := best[k].(string); return red(s) }
	files := []string{}
	if l, ok := best["files"].([]any); ok {
		for _, f := range l {
			if s, ok := f.(string); ok {
				files = append(files, red(s))
			}
		}
	}
	aw := map[string]any{"kind": str("kind"), "summary": str("summary"), "command": str("command"), "files": files}
	kind, _ := best["kind"].(string)
	if kind == "handoff" {
		aw["to"] = str("to")
	}
	if qs, ok := best["questions"].([]any); ok && kind == "question" {
		questions, truncated := cleanQuestions(qs, red)
		aw["questions"] = questions
		if truncated {
			aw["truncated"] = true
		}
	}
	return map[string]any{"outcome": "await", "await_id": best["id"], "await": aw}, nil
}

func cleanQuestions(qs []any, red func(string) string) ([]any, bool) {
	var valid []map[string]any
	for _, v := range qs {
		q, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := q["text"].(string); !ok {
			continue
		}
		if a, _ := q["audience"].(string); a != "business" && a != "technical" && a != "reporter" {
			continue
		}
		valid = append(valid, q)
	}
	truncated := len(valid) > maxQuestions
	if truncated {
		valid = valid[:maxQuestions]
	}
	index := func(v any, n int) any {
		if f, ok := v.(float64); ok && f == float64(int(f)) && int(f) >= 0 && int(f) < n {
			return int(f)
		}
		return nil
	}
	out := make([]any, 0, len(valid))
	for _, q := range valid {
		var all []any
		if l, ok := q["options"].([]any); ok {
			for _, o := range l {
				if _, ok := o.(string); ok {
					all = append(all, o)
				} else if m, ok := o.(map[string]any); ok {
					if _, ok := m["label"].(string); ok {
						all = append(all, o)
					}
				}
			}
		}
		if len(all) > maxOptions {
			truncated = true
			all = all[:maxOptions]
		}
		structured := false
		opts := make([]any, 0, len(all))
		for _, o := range all {
			if s, ok := o.(string); ok {
				opts = append(opts, red(s))
				continue
			}
			structured = true
			m := o.(map[string]any)
			label, _ := m["label"].(string)
			detail, _ := m["detail"].(string)
			cons, _ := m["consequence"].(string)
			opts = append(opts, map[string]any{"label": red(label), "detail": cut(red(detail), maxDetail), "consequence": cut(red(cons), maxDetail)})
		}
		text, _ := q["text"].(string)
		audience, _ := q["audience"].(string)
		one := map[string]any{"text": red(text), "options": opts, "audience": audience}
		_, hasSit := q["situation"]
		_, hasRec := q["recommended"]
		_, hasDef := q["default_if_silent"]
		if structured || hasSit || hasRec || hasDef {
			sit, _ := q["situation"].(string)
			one["situation"] = cut(red(sit), maxSituation)
			one["recommended"] = index(q["recommended"], len(opts))
			one["default_if_silent"] = index(q["default_if_silent"], len(opts))
		}
		out = append(out, one)
	}
	return out, truncated
}

var prURLRE = regexp.MustCompile(`^https://[^/]+/[^/]+/([A-Za-z0-9._-]+)/pull/\d+`)

// prOutcome: the PR of the worktree's branch is `pr` when its head is the
// commit checked out, `moved` when it is another (someone pushed meanwhile).
func prOutcome(in ReportInput, red func(string) string) (map[string]any, error) {
	if in.PR == nil || in.Head == nil {
		return nil, nil
	}
	pr, ok, err := in.PR(in.Cwd)
	if err != nil || !ok {
		// No PR, or gh could not tell: this turn has no PR outcome. The next Stop looks again.
		return nil, nil //nolint:nilerr // a failed lookup must not break the session's Stop hook
	}
	m := prURLRE.FindStringSubmatch(pr.URL)
	if m == nil || pr.Number <= 0 || pr.HeadSHA == "" {
		return nil, nil
	}
	head, err := in.Head(in.Cwd)
	if err != nil {
		return nil, nil //nolint:nilerr // same: cannot tell pr from moved, so no outcome yet
	}
	rep := map[string]any{"repo": m[1], "pr_number": pr.Number, "head_sha": pr.HeadSHA}
	if strings.TrimSpace(head) != pr.HeadSHA {
		// The run committed on top of the PR and did not push: nothing moved, the next Stop looks again.
		if in.Ahead != nil && in.Ahead(in.Cwd, pr.HeadSHA) {
			return nil, nil
		}
		rep["outcome"] = "moved"
		return rep, nil
	}
	rep["outcome"] = "pr"
	var s struct {
		Cause string `json:"cause"`
		Fix   string `json:"fix"`
	}
	if readSmallJSON(filepath.Join(in.OutDir, "summary.json"), &s) && (strings.TrimSpace(s.Cause) != "" || strings.TrimSpace(s.Fix) != "") {
		rep["summary"] = map[string]any{
			"cause": cut(red(strings.TrimSpace(s.Cause)), maxSummary),
			"fix":   cut(red(strings.TrimSpace(s.Fix)), maxSummary),
		}
	}
	return rep, nil
}

var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// noChange is $ZNF_OUT/no-change.json: the run judged the item needs no code change.
func noChange(in ReportInput, red func(string) string) map[string]any {
	var raw struct {
		Summary  string         `json:"summary"`
		Evidence map[string]any `json:"evidence"`
	}
	if !readSmallJSON(filepath.Join(in.OutDir, "no-change.json"), &raw) || strings.TrimSpace(raw.Summary) == "" {
		return nil
	}
	rep := map[string]any{"outcome": "no_change", "summary": cut(red(strings.TrimSpace(raw.Summary)), maxSummary)}
	ev := raw.Evidence
	str := func(k string) string { s, _ := ev[k].(string); return s }
	switch str("kind") {
	case "fixed_in_release":
		if repoNameRE.MatchString(str("repo")) && commitRE.MatchString(str("commit")) && str("tag") != "" && len([]rune(str("tag"))) <= 100 {
			rep["evidence"] = map[string]any{"kind": "fixed_in_release", "repo": str("repo"), "commit": str("commit"), "tag": red(str("tag"))}
		}
	case "transient":
		if note := strings.TrimSpace(str("note")); note != "" {
			rep["evidence"] = map[string]any{"kind": "transient", "note": cut(red(note), 300)}
		}
	}
	return rep
}

// transcriptLines calls fn for each JSON line of this turn's part of the transcript.
func transcriptLines(in ReportInput, fn func(ev map[string]any)) {
	if in.TranscriptPath == "" {
		return
	}
	f, err := os.Open(in.TranscriptPath) //nolint:gosec // G304 -- the path Claude Code names in its hook input
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	if in.TranscriptFrom > 0 {
		if fi, err := f.Stat(); err == nil && in.TranscriptFrom <= fi.Size() {
			if _, err := f.Seek(in.TranscriptFrom, io.SeekStart); err != nil {
				return
			}
		}
	}
	br := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var ev map[string]any
			if json.Unmarshal(line, &ev) == nil {
				fn(ev)
			}
		}
		if err != nil {
			return
		}
	}
}

func resetISO(v any) any {
	if f, ok := v.(float64); ok && f > 0 && f == float64(int64(f)) {
		return time.Unix(int64(f), 0).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return nil
}

// seatLimit: the transcript says the Claude seat hit its usage limit and the
// session did not go on after it (a real assistant message after the limit
// means the limit was an earlier turn's).
func seatLimit(in ReportInput) map[string]any {
	hit := false
	var reset any
	transcriptLines(in, func(ev map[string]any) {
		msg, _ := ev["message"].(map[string]any)
		if model, _ := msg["model"].(string); hit && ev["type"] == "assistant" && ev["api_error"] == nil && ev["isSidechain"] != true && model != "" && model != "<synthetic>" {
			hit, reset = false, nil
		}
		if ev["type"] == "rate_limit_event" {
			if info, _ := ev["rate_limit_info"].(map[string]any); info["status"] == "rejected" {
				if r := resetISO(info["resetsAt"]); r != nil {
					reset = r
				}
			}
		}
		if ev["api_error"] == "usage_limit_reached" {
			hit = true
			params, _ := ev["api_error_params"].(map[string]any)
			info, _ := params["rate_limit_info"].(map[string]any)
			if r := resetISO(info["resetsAt"]); r != nil {
				reset = r
			}
		}
	})
	if !hit {
		return nil
	}
	return map[string]any{"outcome": "seat_limit", "reset_at": reset}
}

// runMeta: claude_version from the transcript's own lines, kit_version, model
// and tokens as agent-report.mjs counts them (first assistant model; input+output
// tokens once per message id; sidechain and <synthetic> lines aside).
func runMeta(in ReportInput, red func(string) string) map[string]any {
	var version, model string
	var tokens, cache int64
	var haveTokens, haveCache bool
	counted := map[string]bool{}
	transcriptLines(in, func(ev map[string]any) {
		if v, _ := ev["version"].(string); v != "" && version == "" {
			version = v
		}
		msg, _ := ev["message"].(map[string]any)
		if ev["type"] != "assistant" || ev["isSidechain"] == true || msg == nil || msg["model"] == "<synthetic>" {
			return
		}
		if m, _ := msg["model"].(string); m != "" && model == "" {
			model = m
		}
		id, _ := msg["id"].(string)
		u, _ := msg["usage"].(map[string]any)
		inT, ok1 := intOf(u["input_tokens"])
		outT, ok2 := intOf(u["output_tokens"])
		if id == "" || counted[id] || !ok1 || !ok2 {
			return
		}
		counted[id] = true
		tokens += inT + outT
		haveTokens = true
		for _, k := range []string{"cache_read_input_tokens", "cache_creation_input_tokens"} {
			if n, ok := intOf(u[k]); ok {
				cache += n
				haveCache = true
			}
		}
	})
	if in.KitVersion == "" && version == "" && model == "" && !haveTokens {
		return nil
	}
	meta := map[string]any{"claude_version": cut(red(version), maxMeta), "kit_version": cut(red(in.KitVersion), maxMeta), "team_rules": 0, "model": nil, "tokens": nil, "cache_tokens": nil}
	if model != "" {
		meta["model"] = cut(red(model), maxMeta)
	}
	if haveTokens {
		meta["tokens"] = tokens
	}
	if haveCache {
		meta["cache_tokens"] = cache
	}
	return meta
}

func intOf(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int64(f)) || f < 0 {
		return 0, false
	}
	return int64(f), true
}

// WriteReport writes report.json into dir through a temp file and a rename, so
// the daemon never reads half of it.
func WriteReport(dir string, rep map[string]any) error {
	b, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "report.json"), append(b, '\n'))
}

// ExecPR is the PR lookup `zenify agent report` uses: gh in the worktree.
func ExecPR(dir string) (PRInfo, bool, error) {
	cmd := exec.Command("gh", "pr", "view", "--json", "number,headRefOid,url") //nolint:gosec // fixed argv
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		// gh exits 1 with "no pull requests found" when the branch has none.
		return PRInfo{}, false, nil //nolint:nilerr // see above; a missing gh reads the same as no PR
	}
	var v struct {
		Number  int    `json:"number"`
		HeadSHA string `json:"headRefOid"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return PRInfo{}, false, err
	}
	return PRInfo{Number: v.Number, HeadSHA: v.HeadSHA, URL: v.URL}, true, nil
}

// ExecHead is `git rev-parse HEAD` in dir.
func ExecHead(dir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "HEAD") //nolint:gosec // fixed argv
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// ExecAhead is `git merge-base --is-ancestor <prHead> HEAD` in dir.
func ExecAhead(dir, prHead string) bool {
	if !commitRE.MatchString(prHead) {
		return false
	}
	cmd := exec.Command("git", "merge-base", "--is-ancestor", prHead, "HEAD") //nolint:gosec // prHead is 40 hex
	cmd.Dir = dir
	return cmd.Run() == nil
}

// sentHas reports whether the daemon delivered a report of one of these outcomes for this run (out/sent.json).
func sentHas(out string, outcomes ...string) bool {
	for _, o := range loadSent(out).Outcomes {
		for _, w := range outcomes {
			if o == w {
				return true
			}
		}
	}
	return false
}
