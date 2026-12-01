package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/trackstats"
)

var bidOutRe = regexp.MustCompile(`^track: (b-\d{6}-[0-9a-f]{4})\n$`)

type statsBacklog struct {
	Backlog struct {
		Items []struct {
			Source, ID, Repo, Est, Ref, Title string
		}
		GhError string
	}
}

func trackBacklogStats(t *testing.T, ws string, extra ...string) statsBacklog {
	t.Helper()
	out, err := runTrack(t, ws, append([]string{"stats", "--json"}, extra...)...)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	var s statsBacklog
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("stats json: %v\n%s", err, out)
	}
	return s
}

// noGh replaces the gh search seam with one that finds nothing.
func fakeGh(t *testing.T, fn func(owner, role string) ([]trackstats.Issue, error)) {
	t.Helper()
	old := trackGhSearch
	trackGhSearch = fn
	t.Cleanup(func() { trackGhSearch = old })
}

func noGh(t *testing.T) {
	t.Helper()
	fakeGh(t, func(string, string) ([]trackstats.Issue, error) { return nil, nil })
}

func addBacklog(t *testing.T, ws string, args ...string) string {
	t.Helper()
	out, err := runTrack(t, ws, append([]string{"backlog", "add"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	m := bidOutRe.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("add output %q", out)
	}
	return m[1]
}

// SC-30
func TestTrackBacklog_AddFromDropStats(t *testing.T) {
	noGh(t)
	ws := trackWS(t, true)
	bid := addBacklog(t, ws, "x", "--repo", "kit", "--est", "M")
	if !regexp.MustCompile(`· backlog · ` + bid + ` · kit · M · - · x\n$`).MatchString(trackLog(t, ws)) {
		t.Fatalf("log = %q", trackLog(t, ws))
	}
	s := trackBacklogStats(t, ws)
	if len(s.Backlog.Items) != 1 || s.Backlog.Items[0].Source != "manual" || s.Backlog.Items[0].ID != bid || s.Backlog.Items[0].Est != "M" {
		t.Fatalf("items = %+v", s.Backlog.Items)
	}
	if _, err := runTrack(t, ws, "start", "--kind", "cook", "--repo", "kit", "--est", "M", "--from", bid); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(trackLog(t, ws)), " · kit · M · "+bid) {
		t.Fatalf("start row lacks --from: %q", trackLog(t, ws))
	}
	if s := trackBacklogStats(t, ws); len(s.Backlog.Items) != 0 {
		t.Fatalf("item survived start --from: %+v", s.Backlog.Items)
	}
}

func TestTrackBacklog_DropRules(t *testing.T) {
	noGh(t)
	ws := trackWS(t, true)
	bid := addBacklog(t, ws, "x", "--repo", "kit", "--ref", "memory:foo")
	before := trackLog(t, ws)
	for _, id := range []string{"b-261030-ffff", "nonsense", "repos/kit/.znf/sdd/p/notprogress.md:3"} {
		if _, err := runTrack(t, ws, "backlog", "drop", id); err == nil {
			t.Errorf("drop %q must fail", id)
		}
	}
	if trackLog(t, ws) != before {
		t.Fatalf("log changed by failed drops: %q", trackLog(t, ws))
	}
	out, err := runTrack(t, ws, "backlog", "drop", bid)
	if err != nil || out != "track: dropped "+bid+"\n" {
		t.Fatalf("drop: %q %v", out, err)
	}
	after := trackLog(t, ws)
	if _, err := runTrack(t, ws, "backlog", "drop", bid); err == nil {
		t.Fatal("second drop must fail")
	}
	if trackLog(t, ws) != after {
		t.Fatal("log changed by a second drop")
	}
	// An sdd id of the right shape is accepted once.
	sdd := "repos/kit/.znf/sdd/p/progress.md:7"
	if _, err := runTrack(t, ws, "backlog", "drop", sdd); err != nil {
		t.Fatal(err)
	}
	if _, err := runTrack(t, ws, "backlog", "drop", sdd); err == nil {
		t.Fatal("second sdd drop must fail")
	}
}

func TestTrackBacklog_AddRejectsBadInput(t *testing.T) {
	ws := trackWS(t, true)
	for _, args := range [][]string{
		{"", "--repo", "kit"},
		{"x\ny", "--repo", "kit"},
		{"x", "--repo", ""},
		{"x"},
		{"x", "--repo", "kit", "--est", "X"},
		{"x", "--repo", "kit", "--ref", "ftp://x"},
		{"x", "--repo", "kit", "--ref", "memory:"},
	} {
		if _, err := runTrack(t, ws, append([]string{"backlog", "add"}, args...)...); err == nil {
			t.Errorf("%q must fail", args)
		}
	}
	if got := trackLog(t, ws); got != "" {
		t.Fatalf("log = %q", got)
	}
}

func TestTrackBacklog_OffPrintsOff(t *testing.T) {
	ws := trackWS(t, false)
	for _, args := range [][]string{
		{"backlog", "add", "x", "--repo", "kit"},
		{"backlog", "drop", "b-261030-ffff"},
		{"onboard", "memory"},
		{"onboard", "history", "--write"},
	} {
		out, err := runTrack(t, ws, args...)
		if err != nil || out != "track: off\n" {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, ".zenify", "track")); !os.IsNotExist(err) {
		t.Fatalf("track dir must not exist: %v", err)
	}
}

func TestTrackStart_FromRules(t *testing.T) {
	ws := trackWS(t, true)
	bid := addBacklog(t, ws, "x", "--repo", "kit")
	if _, err := runTrack(t, ws, "backlog", "drop", bid); err != nil {
		t.Fatal(err)
	}
	before := trackLog(t, ws)
	for _, from := range []string{bid, "b-261030-ffff", "ftp://x", "https://a b"} {
		if _, err := runTrack(t, ws, "start", "--kind", "cook", "--repo", "kit", "--from", from); err == nil {
			t.Errorf("--from %q must fail", from)
		}
	}
	if trackLog(t, ws) != before {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}
	if _, err := runTrack(t, ws, "start", "--kind", "cook", "--repo", "kit", "--from", "https://github.com/o/r/issues/1"); err != nil {
		t.Fatal(err)
	}
}

func startFrom(t *testing.T, ws, from string) (string, error) {
	t.Helper()
	return runTrack(t, ws, "start", "--kind", "cook", "--repo", "kit", "--from", from)
}

// FR-4.1, FR-4.4: a source item is taken once; an ended item does not come back.
func TestTrackStart_FromTaken(t *testing.T) {
	const from = "b-261103-0001"
	ws := trackWS(t, true)
	dir := filepath.Join(ws, ".zenify", "track")
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The backlog row for from must exist: a start only accepts a known bid.
	if err := os.WriteFile(filepath.Join(dir, "log.md"), []byte("2026-11-03T01:00:00Z · backlog · "+from+" · kit · M · - · item\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := startFrom(t, ws, from)
	if err != nil {
		t.Fatal(err)
	}
	a := trackOutRe.FindStringSubmatch(out)[1]
	if err := os.WriteFile(filepath.Join(dir, "sessions", "abcdef0123456789.log"), []byte("2026-11-03T01:01:00Z · bind · "+a+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	before := trackLog(t, ws)
	_, err = startFrom(t, ws, from)
	if err == nil || !strings.Contains(err.Error(), "track: "+from+" is taken by "+a+" (session abcdef01)") {
		t.Fatalf("running: err = %v", err)
	}
	if trackLog(t, ws) != before {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}

	if _, err := runTrack(t, ws, "end", a, "--cancelled", "--rounds", "0"); err != nil {
		t.Fatal(err)
	}
	before = trackLog(t, ws)
	_, err = startFrom(t, ws, from)
	if err == nil || !strings.Contains(err.Error(), "track: "+from+" was taken by "+a+" (ended)") {
		t.Fatalf("ended: err = %v", err)
	}
	if trackLog(t, ws) != before {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}
}

// An open GitHub/Plane item whose earlier task ended is still unfinished work: a new
// start may take it again (otherwise it is listed in the backlog but cannot be started).
func TestTrackStart_FromURLTakenAgainAfterEnd(t *testing.T) {
	const from = "https://github.com/o/r/issues/19"
	ws := trackWS(t, true)
	if err := os.MkdirAll(filepath.Join(ws, ".zenify", "track", "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := startFrom(t, ws, from)
	if err != nil {
		t.Fatal(err)
	}
	a := trackOutRe.FindStringSubmatch(out)[1]
	if _, err := startFrom(t, ws, from); err == nil || !strings.Contains(err.Error(), "is taken by "+a) {
		t.Fatalf("running: err = %v", err)
	}
	if _, err := runTrack(t, ws, "end", a, "--done", "--rounds", "0"); err != nil {
		t.Fatal(err)
	}
	if _, err := startFrom(t, ws, from); err != nil {
		t.Fatalf("ended: start --from an open issue again failed: %v", err)
	}
}

// FR-4.1: no bind in any session log prints "session -".
func TestTrackStart_FromTakenNoSession(t *testing.T) {
	ws := trackWS(t, true)
	const from = "https://github.com/o/r/issues/9"
	out, err := startFrom(t, ws, from)
	if err != nil {
		t.Fatal(err)
	}
	a := trackOutRe.FindStringSubmatch(out)[1]
	_, err = startFrom(t, ws, from)
	if err == nil || !strings.Contains(err.Error(), from+" is taken by "+a+" (session -)") {
		t.Fatalf("err = %v", err)
	}
}

// FR-4.2: an SDD id is a valid --from and needs no backlog row.
func TestTrackStart_FromSDD(t *testing.T) {
	ws := trackWS(t, true)
	if _, err := startFrom(t, ws, "repos/r/.znf/sdd/p/progress.md:12"); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m) · start · cook-\d{6}-[0-9a-f]{4} · cook · kit · - · repos/r/\.znf/sdd/p/progress\.md:12\n`).MatchString(trackLog(t, ws)) {
		t.Fatalf("log = %q", trackLog(t, ws))
	}
	before := trackLog(t, ws)
	if _, err := startFrom(t, ws, "repos/../x"); err == nil {
		t.Fatal("repos/../x must fail")
	}
	if trackLog(t, ws) != before {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}
}

// FR-4.1: eight concurrent starts on one --from, exactly one wins.
func TestTrackStart_FromConcurrent(t *testing.T) {
	ws := trackWS(t, true)
	const from = "repos/r/.znf/sdd/p/progress.md:2"
	// Each holder keeps the lock for milliseconds; a 30s timeout cannot expire under -race.
	shrinkLock(t, 30*time.Second)
	var wg sync.WaitGroup
	var ok, taken atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Called below the cobra layer: NewRootCmd sets a package global per run.
			_, err := runTrackStart(io.Discard, filepath.Join(ws, ".zenify", "track", "log.md"), "cook", "kit", "-", from)
			switch {
			case err == nil:
				ok.Add(1)
			case strings.Contains(err.Error(), "is taken by"):
				taken.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || taken.Load() != 7 {
		t.Fatalf("ok=%d taken=%d", ok.Load(), taken.Load())
	}
	if n := strings.Count(trackLog(t, ws), " · start · "); n != 1 {
		t.Fatalf("start rows = %d in %q", n, trackLog(t, ws))
	}
}

// Task 2 review focus 5: a beat without a live json still hides a stale item.
func TestTrackStats_StaleHiddenByBeatOnly(t *testing.T) {
	noGh(t)
	ws := trackWS(t, true)
	dir := filepath.Join(ws, ".zenify", "track")
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "live"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-8 * 24 * time.Hour).Format(time.RFC3339)
	const id = "cook-261020-0001"
	if err := os.WriteFile(filepath.Join(dir, "log.md"), []byte(old+" · start · "+id+" · cook · kit · M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions", "sess1.log"), []byte(old+" · bind · "+id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := trackBacklogStats(t, ws); len(s.Backlog.Items) != 1 {
		t.Fatalf("no beat: items = %+v", s.Backlog.Items)
	}
	if err := os.WriteFile(filepath.Join(dir, "live", "sess1.beat"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if s := trackBacklogStats(t, ws); len(s.Backlog.Items) != 0 {
		t.Fatalf("fresh beat: items = %+v", s.Backlog.Items)
	}
}

func TestTrackOnboardMemory(t *testing.T) {
	ws := trackWS(t, true)
	if _, err := runTrack(t, ws, "onboard", "memory"); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ · onboard · memory\n$`).MatchString(trackLog(t, ws)) {
		t.Fatalf("log = %q", trackLog(t, ws))
	}
	out, err := runTrack(t, ws, "stats", "--json")
	if err != nil || !strings.Contains(out, `"onboarded": true`) {
		t.Fatalf("stats: %q %v", out, err)
	}
}

func gitRepoWithOrigin(t *testing.T, ws, name, url string) {
	t.Helper()
	dir := filepath.Join(ws, "repos", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{{"init", "-q"}, {"remote", "add", "origin", url}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
}

// SC-37
func TestTrackStats_GhOwnersAndCache(t *testing.T) {
	ws := trackWS(t, true)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	gitRepoWithOrigin(t, ws, "b", "https://github.com/Z/b")
	gitRepoWithOrigin(t, ws, "c", "ssh://git@github.com/Y/c.git")
	var mu sync.Mutex
	var calls []string
	fakeGh(t, func(owner, role string) ([]trackstats.Issue, error) {
		mu.Lock()
		calls = append(calls, owner+"/"+role)
		mu.Unlock()
		return []trackstats.Issue{{URL: "https://github.com/" + owner + "/r/issues/1", Repo: "r", Title: "issue " + owner, CreatedAt: time.Now().Add(-48 * time.Hour)}}, nil
	})
	s := trackBacklogStats(t, ws)
	want := map[string]bool{"Y/assignee": true, "Y/author": true, "Z/assignee": true, "Z/author": true}
	if len(calls) != 4 {
		t.Fatalf("calls = %v", calls)
	}
	for _, c := range calls {
		if !want[c] {
			t.Fatalf("unexpected call %q in %v", c, calls)
		}
		delete(want, c)
	}
	// Both roles return the same issue per owner: merged by URL, so 2 items.
	if len(s.Backlog.Items) != 2 || s.Backlog.GhError != "" {
		t.Fatalf("backlog = %+v", s.Backlog)
	}
	calls = nil
	s = trackBacklogStats(t, ws)
	if len(calls) != 0 || len(s.Backlog.Items) != 2 {
		t.Fatalf("second run within 5 min: calls %v items %d", calls, len(s.Backlog.Items))
	}
	trackBacklogStats(t, ws, "--force")
	if len(calls) != 4 {
		t.Fatalf("--force must bypass the cache: calls %v", calls)
	}
	entries, _ := filepath.Glob(filepath.Join(ws, ".zenify", "track", "backlog-gh*"))
	if len(entries) != 1 || !strings.HasSuffix(entries[0], "backlog-gh.json") {
		t.Fatalf("cache files = %v (temp file left behind?)", entries)
	}
}

func TestTrackStats_GhCacheExpires(t *testing.T) {
	ws := trackWS(t, true)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	var n atomic.Int32
	fakeGh(t, func(string, string) ([]trackstats.Issue, error) { n.Add(1); return nil, nil })
	trackBacklogStats(t, ws)
	if n.Load() != 2 {
		t.Fatalf("calls = %d", n.Load())
	}
	p := filepath.Join(ws, ".zenify", "track", "backlog-gh.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["fetchedAt"] = time.Now().Add(-6 * time.Minute).UTC().Format(time.RFC3339)
	b, _ = json.Marshal(m)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	trackBacklogStats(t, ws)
	if n.Load() != 4 {
		t.Fatalf("expired cache must refetch: calls = %d", n.Load())
	}
}

func TestTrackStats_GhErrorNamesOwnerAndRole(t *testing.T) {
	ws := trackWS(t, true)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	fakeGh(t, func(owner, role string) ([]trackstats.Issue, error) {
		if role == "author" {
			return nil, fmt.Errorf("boom")
		}
		return []trackstats.Issue{{URL: "https://github.com/Z/r/issues/9", Repo: "r", Title: "kept", CreatedAt: time.Now()}}, nil
	})
	if _, err := runTrack(t, ws, "backlog", "add", "m", "--repo", "kit"); err != nil {
		t.Fatal(err)
	}
	s := trackBacklogStats(t, ws)
	if !strings.Contains(s.Backlog.GhError, "Z") || !strings.Contains(s.Backlog.GhError, "author") || !strings.Contains(s.Backlog.GhError, "boom") || strings.Contains(s.Backlog.GhError, "assignee") {
		t.Fatalf("ghError = %q", s.Backlog.GhError)
	}
	if len(s.Backlog.Items) != 2 {
		t.Fatalf("items of the successful search and other sources must stay: %+v", s.Backlog.Items)
	}
	// The failure sets a backoff: the next run makes no search and still shows the error.
	var n atomic.Int32
	fakeGh(t, func(string, string) ([]trackstats.Issue, error) { n.Add(1); return nil, nil })
	s = trackBacklogStats(t, ws)
	if n.Load() != 0 || !strings.Contains(s.Backlog.GhError, "boom") {
		t.Fatalf("calls during backoff = %d, ghError = %q", n.Load(), s.Backlog.GhError)
	}
	// --force retries a plain failure (only a rate limit is waited out).
	trackBacklogStats(t, ws, "--force")
	if n.Load() != 2 {
		t.Fatalf("calls after --force = %d", n.Load())
	}
}

func TestTrackStats_CorruptCacheSurfacesButExitsZero(t *testing.T) {
	ws := trackWS(t, true)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	noGh(t)
	dir := filepath.Join(ws, ".zenify", "track")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backlog-gh.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := trackBacklogStats(t, ws)
	if !strings.Contains(s.Backlog.GhError, "backlog-gh.json") {
		t.Fatalf("ghError = %q", s.Backlog.GhError)
	}
}

func TestTrackStats_UnwritableCacheSurfaces(t *testing.T) {
	ws := trackWS(t, true)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	noGh(t)
	// A directory named backlog-gh.json cannot be replaced by rename and cannot be read as a file.
	if err := os.MkdirAll(filepath.Join(ws, ".zenify", "track", "backlog-gh.json", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := trackBacklogStats(t, ws)
	if !strings.Contains(s.Backlog.GhError, "backlog-gh.json") {
		t.Fatalf("ghError = %q", s.Backlog.GhError)
	}
}

func TestTrackStats_SDDScan(t *testing.T) {
	noGh(t)
	ws := trackWS(t, true)
	write := func(rel, body string) {
		p := filepath.Join(ws, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("repos/kit/.worktrees/x/.znf/sdd/p/progress.md", "Task 1: complete\nTask 2: minor (deferred): rename the helper\nTask 3: parked — dead branch in parse — Ruling: out of scope\n")
	write("repos/hub/.znf/sdd/q/progress.md", "x\nTask 4: minor (deferred): tidy logs\n[be] Task 6: parked — prefixed line\n")
	write("repos/hub/.znf/sdd/q/other.md", "Task 5: minor (deferred): not a ledger\n")
	s := trackBacklogStats(t, ws)
	got := map[string]string{}
	for _, it := range s.Backlog.Items {
		if it.Source != "sdd" {
			t.Fatalf("unexpected %+v", it)
		}
		got[it.ID] = it.Repo + "|" + it.Title
	}
	// One row per ledger; other.md is not a ledger.
	want := map[string]string{
		"repos/kit/.worktrees/x/.znf/sdd/p/progress.md": "kit|p: 2 SDD findings",
		"repos/hub/.znf/sdd/q/progress.md":              "hub|q: 2 SDD findings",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, err := runTrack(t, ws, "backlog", "drop", "repos/hub/.znf/sdd/q/progress.md:2"); err != nil {
		t.Fatal(err)
	}
	// The SDD items now come from the cache; the dropped line leaves the ledger's count.
	s = trackBacklogStats(t, ws)
	titles := map[string]bool{}
	for _, it := range s.Backlog.Items {
		titles[it.Title] = true
	}
	if len(s.Backlog.Items) != 2 || !titles["q: 1 SDD finding"] {
		t.Fatalf("drop must lower the ledger count: %+v", s.Backlog.Items)
	}
	// The whole ledger drops by its path.
	if _, err := runTrack(t, ws, "backlog", "drop", "repos/hub/.znf/sdd/q/progress.md"); err != nil {
		t.Fatal(err)
	}
	if s := trackBacklogStats(t, ws); len(s.Backlog.Items) != 1 || s.Backlog.Items[0].Repo != "kit" {
		t.Fatalf("drop of the ledger must hide its row: %+v", s.Backlog.Items)
	}
}

func TestTrackStats_OffSkipsGhAndScan(t *testing.T) {
	ws := trackWS(t, false)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	fakeGh(t, func(string, string) ([]trackstats.Issue, error) {
		t.Error("gh called while track is off")
		return nil, nil
	})
	out, err := runTrack(t, ws, "stats", "--json")
	if err != nil || !strings.Contains(out, `"enabled": false`) {
		t.Fatalf("%q %v", out, err)
	}
}

func TestTrackStats_RepoWithoutOriginIsSkippedSilently(t *testing.T) {
	ws := trackWS(t, true)
	gitRepoWithOrigin(t, ws, "a", "git@github.com:Z/a.git")
	noOrigin := filepath.Join(ws, "repos", "local-only")
	if out, err := exec.Command("git", "init", "-q", noOrigin).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	// A hidden directory under repos/ (e.g. repos/.claude) is not a repo: skipped, not an error.
	if err := os.MkdirAll(filepath.Join(ws, "repos", ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var owners []string
	fakeGh(t, func(owner, role string) ([]trackstats.Issue, error) {
		mu.Lock()
		owners = append(owners, owner)
		mu.Unlock()
		return nil, nil
	})
	s := trackBacklogStats(t, ws)
	if s.Backlog.GhError != "" {
		t.Fatalf("ghError = %q", s.Backlog.GhError)
	}
	for _, o := range owners {
		if o != "Z" {
			t.Fatalf("owners asked = %v", owners)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, ".zenify", "track", "backlog-gh.json")); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
}

// A directory that is not a git repository is a real failure and must surface.
func TestTrackStats_NonGitRepoDirStillSurfaces(t *testing.T) {
	ws := trackWS(t, true)
	if err := os.MkdirAll(filepath.Join(ws, "repos", "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	noGh(t)
	if s := trackBacklogStats(t, ws); !strings.Contains(s.Backlog.GhError, "repos/plain") {
		t.Fatalf("ghError = %q", s.Backlog.GhError)
	}
}

func shrinkLock(t *testing.T, timeout time.Duration) {
	t.Helper()
	to, po := trackLockTimeout, trackLockPoll
	trackLockTimeout, trackLockPoll = timeout, 5*time.Millisecond
	t.Cleanup(func() { trackLockTimeout, trackLockPoll = to, po })
}

// Two lockers in one process exclude each other (flock is per open file description); release frees the lock.
func TestTrackLock_Excludes(t *testing.T) {
	shrinkLock(t, 100*time.Millisecond)
	ws := trackWS(t, true)
	logPath := filepath.Join(ws, ".zenify", "track", "log.md")
	unlock, err := lockTrackLog(logPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = lockTrackLog(logPath)
	if err == nil || !strings.Contains(err.Error(), "track: log is locked (another track command is running)") {
		t.Fatalf("second locker: err = %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(logPath), "log.lock")); err != nil {
		t.Fatalf("release must keep the lock file: %v", err)
	}
	unlock2, err := lockTrackLog(logPath)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	if err := unlock2(); err != nil {
		t.Fatal(err)
	}
}

// A lock held by a closed fd (what a crashed holder leaves) is free, even though the file exists.
func TestTrackLock_ClosedHolderIsFree(t *testing.T) {
	shrinkLock(t, 100*time.Millisecond)
	ws := trackWS(t, true)
	logPath := filepath.Join(ws, ".zenify", "track", "log.md")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(logPath), "log.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := tryLockFile(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockTrackLog(logPath)
	if err != nil {
		t.Fatalf("closed holder must not block: %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

// With --from, a held lock blocks start and the log stays untouched.
func TestTrackStart_LockedFails(t *testing.T) {
	shrinkLock(t, 100*time.Millisecond)
	ws := trackWS(t, true)
	logPath := filepath.Join(ws, ".zenify", "track", "log.md")
	unlock, err := lockTrackLog(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := unlock(); err != nil {
			t.Error(err)
		}
	}()
	before := trackLog(t, ws)
	_, err = startFrom(t, ws, "repos/r/.znf/sdd/p/progress.md:4")
	if err == nil || !strings.Contains(err.Error(), "log is locked") {
		t.Fatalf("err = %v", err)
	}
	if trackLog(t, ws) != before {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}
}

// A failed lock release is reported on the command's err writer, not swallowed.
func TestTrackStart_ReleaseErrorWarns(t *testing.T) {
	var errW strings.Builder
	releaseTrackLock(&errW, "/w/.zenify/track/log.md", func() error { return errors.New("boom") })
	if want := "track: unlock " + filepath.Join("/w/.zenify/track", "log.lock") + ": boom"; !strings.HasPrefix(errW.String(), want) {
		t.Fatalf("warning = %q", errW.String())
	}
}

// An SDD id carrying the field separator or a newline would corrupt the log.
func TestTrackStart_FromSDDRejectsSeparators(t *testing.T) {
	ws := trackWS(t, true)
	for _, from := range []string{"repos/r/a · b/progress.md:1", "repos/r/a\nb/progress.md:1"} {
		if _, err := startFrom(t, ws, from); err == nil {
			t.Errorf("--from %q must fail", from)
		}
	}
	if trackLog(t, ws) != "" {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}
	// A CR is whitespace, so the ref is no full id and goes to the short-code lookup, which finds nothing.
	_, err := startFrom(t, ws, "repos/r/a\rb/progress.md:1")
	if err == nil || !strings.Contains(err.Error(), "track: no item matches") {
		t.Fatalf("mid-path CR: err = %v", err)
	}
	if trackLog(t, ws) != "" {
		t.Fatalf("log changed: %q", trackLog(t, ws))
	}
	_, err = startFrom(t, ws, "repos/r/.znf/sdd/p/progress.md:12\r")
	if err == nil || !strings.Contains(err.Error(), "track: no item matches") {
		t.Fatalf("CR: err = %v", err)
	}
}

// A ledger and a finding inside it overlap: taking one blocks the other, both ways.
func TestTrackStart_FromSDDLedgerOverlap(t *testing.T) {
	const ledger = "repos/r/.znf/sdd/p/progress.md"
	for _, c := range []struct{ first, second string }{{ledger, ledger + ":2"}, {ledger + ":2", ledger}} {
		ws := trackWS(t, true)
		out, err := startFrom(t, ws, c.first)
		if err != nil {
			t.Fatal(err)
		}
		a := trackOutRe.FindStringSubmatch(out)[1]
		before := trackLog(t, ws)
		_, err = startFrom(t, ws, c.second)
		if err == nil || !strings.Contains(err.Error(), "track: "+c.second+" is taken by "+a) {
			t.Fatalf("%s after %s: err = %v", c.second, c.first, err)
		}
		if trackLog(t, ws) != before {
			t.Fatalf("log changed: %q", trackLog(t, ws))
		}
		// Another finding of another ledger is free.
		if _, err := startFrom(t, ws, "repos/r/.znf/sdd/q/progress.md:2"); err != nil {
			t.Fatal(err)
		}
		// Once the first run ends, the rest of the ledger can be taken.
		if _, err := runTrack(t, ws, "end", a, "--cancelled", "--rounds", "0"); err != nil {
			t.Fatal(err)
		}
		if _, err := startFrom(t, ws, c.second); err != nil {
			t.Fatalf("%s after %s ended: %v", c.second, c.first, err)
		}
	}
}
