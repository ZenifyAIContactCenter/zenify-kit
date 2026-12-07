package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/broker/api"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/trackstats"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/version"
)

const bootstrapMarker = "BOOTSTRAP-DIGEST-MARKER"

// seedBootstrap writes a distinctive BOOTSTRAP.txt under the temp HOME at the
// same materialized path readBootstrapDigest reads, so the tests genuinely
// exercise emission/suppression instead of passing because the file is absent.
func seedBootstrap(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, ".zenify", "plugin-marketplace", "plugins", "znf", "skills", "using-zenify-kit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BOOTSTRAP.txt"), []byte(bootstrapMarker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// FR-6.3: sentinel present in ~/.claude/CLAUDE.md => no digest emitted.
func TestSessionStart_SentinelSuppressesDigest(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	seedBootstrap(t, home)
	cdir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(cdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cdir, "CLAUDE.md"),
		[]byte("# local\nznf-discipline-local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := mkWorkspace(t)
	var buf bytes.Buffer
	code := runSessionStart(ws, &buf)
	if code != 0 {
		t.Fatalf("exit=%d want 0", code)
	}
	if strings.Contains(buf.String(), bootstrapMarker) {
		t.Fatal("digest emitted despite sentinel")
	}
}

// FR-6.3: no sentinel => digest emitted raw (matching the shell hook's `cat`).
func TestSessionStart_EmitsDigestWithoutSentinel(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	seedBootstrap(t, home)
	// no ~/.claude/CLAUDE.md at all => sentinelPresent() is false.
	ws := mkWorkspace(t)
	var buf bytes.Buffer
	code := runSessionStart(ws, &buf)
	if code != 0 {
		t.Fatalf("exit=%d want 0", code)
	}
	if !strings.Contains(buf.String(), bootstrapMarker) {
		t.Fatalf("digest not emitted without sentinel; got %q", buf.String())
	}
}

// nudgeServer mimics github's releases/latest 302 and counts hits.
func nudgeServer(t *testing.T, tag string) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Location", "/ZenifyAIContactCenter/zenify-kit/releases/tag/"+tag)
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func setVersion(t *testing.T, v string) {
	t.Helper()
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = v
}

// SC-4: release build behind latest → exactly one nudge line, exit 0, digest still follows.
func TestSessionStart_NudgesWhenNewerRelease(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "")
	seedBootstrap(t, home)
	srv, hits := nudgeServer(t, "v9.9.9")
	t.Setenv("ZENIFY_UPDATE_URL", srv.URL)
	setVersion(t, "0.17.3")

	var buf bytes.Buffer
	if code := runSessionStart(mkWorkspace(t), &buf); code != 0 {
		t.Fatalf("exit=%d want 0", code)
	}
	out := buf.String()
	want := "zenify: v9.9.9 is available (running 0.17.3) — upgrade: "
	if strings.Count(out, "is available") != 1 || !strings.Contains(out, want) {
		t.Fatalf("nudge line missing or duplicated:\n%s", out)
	}
	if !strings.Contains(out, bootstrapMarker) {
		t.Fatalf("digest must still be emitted after the nudge:\n%s", out)
	}
	if strings.Index(out, "is available") > strings.Index(out, bootstrapMarker) {
		t.Fatalf("nudge must come before the digest:\n%s", out)
	}
	if *hits != 1 {
		t.Fatalf("hits = %d, want 1", *hits)
	}
	if _, err := os.Stat(filepath.Join(home, ".zenify", "update-check.json")); err != nil {
		t.Fatalf("cache not written under HOME/.zenify: %v", err)
	}
}

// SC-4: dev build → no request, no line.
func TestSessionStart_DevBuildSkipsUpdateCheck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "")
	srv, hits := nudgeServer(t, "v9.9.9")
	t.Setenv("ZENIFY_UPDATE_URL", srv.URL)
	setVersion(t, "dev")

	var buf bytes.Buffer
	runSessionStart(mkWorkspace(t), &buf)
	if strings.Contains(buf.String(), "is available") || *hits != 0 {
		t.Fatalf("dev build must not check: out=%q hits=%d", buf.String(), *hits)
	}
}

// SC-4: ZENIFY_NO_UPDATE_CHECK set → same as dev.
func TestSessionStart_NoUpdateCheckEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	srv, hits := nudgeServer(t, "v9.9.9")
	t.Setenv("ZENIFY_UPDATE_URL", srv.URL)
	setVersion(t, "0.17.3")

	var buf bytes.Buffer
	runSessionStart(mkWorkspace(t), &buf)
	if strings.Contains(buf.String(), "is available") || *hits != 0 {
		t.Fatalf("opt-out must not check: out=%q hits=%d", buf.String(), *hits)
	}
}

// Up to date → silent.
func TestSessionStart_UpToDateIsSilent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "")
	srv, _ := nudgeServer(t, "v0.17.3")
	t.Setenv("ZENIFY_UPDATE_URL", srv.URL)
	setVersion(t, "0.17.3")

	var buf bytes.Buffer
	runSessionStart(mkWorkspace(t), &buf)
	if strings.Contains(buf.String(), "is available") {
		t.Fatalf("equal versions must not nudge: %q", buf.String())
	}
}

// Network failure → silent, exit 0 (fail-open).
func TestSessionStart_UpdateFailureIsSilent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "")
	srv, _ := nudgeServer(t, "v9.9.9")
	url := srv.URL
	srv.Close()
	t.Setenv("ZENIFY_UPDATE_URL", url)
	setVersion(t, "0.17.3")

	var buf bytes.Buffer
	if code := runSessionStart(mkWorkspace(t), &buf); code != 0 {
		t.Fatalf("exit=%d want 0", code)
	}
	if strings.Contains(buf.String(), "is available") || strings.Contains(buf.String(), "update") {
		t.Fatalf("failure must be silent on stdout: %q", buf.String())
	}
}

// writeBrokerCache writes ~/.zenify/broker/token.json under home.
func writeBrokerCache(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, ".zenify", "broker")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "token.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A dev session learns its prd limits from the cache alone (no network, an
// expired token still counts); lead, role-less and absent caches print nothing.
func TestSessionStart_BrokerRoleLine(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	devLine := "broker: login=devgal role=dev — prd: " + api.DevPrdSummary() + "; cần dữ liệu prd thì dùng stg hoặc nhờ lead\n"                                           //znf:allow-lang
	dataLine := `data: agent tự chạy zenify data run --stg|--prd [--write] -- <lệnh> (dry-run trước; --prd --write chờ "ok" của người dùng; xem _shared/data-scripts.md)` //znf:allow-lang
	agentLine := "broker: login=bot role=agent — prd: read only; ghi prd cần lead, dừng bằng zenify await data-write\n" + dataLine + "\n"                                 //znf:allow-lang
	for name, c := range map[string]struct{ cache, want string }{
		"dev expired": {`{"url":"https://b.example","token":"jwt-secret-value","expires_at":"2000-01-01T00:00:00Z","login":"devgal","role":"dev"}`, devLine + dataLine + "; prd: cần lead\n"}, //znf:allow-lang
		"lead":        {`{"url":"https://b.example","token":"jwt-secret-value","expires_at":"2099-01-01T00:00:00Z","login":"boss","role":"lead"}`, dataLine + "\n"},
		"agent":       {`{"url":"https://b.example","token":"jwt-secret-value","expires_at":"2099-01-01T00:00:00Z","login":"bot","role":"agent"}`, agentLine},
		"no role":     {`{"url":"https://b.example","token":"jwt-secret-value","expires_at":"2099-01-01T00:00:00Z","login":"old"}`, dataLine + "\n"},
		"no cache":    {"", ""},
	} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		if c.cache != "" {
			writeBrokerCache(t, home, c.cache)
		}
		var line bytes.Buffer
		brokerRoleLine(&line)
		if line.String() != c.want {
			t.Errorf("%s: line = %q, want %q", name, line.String(), c.want)
		}
		var buf bytes.Buffer
		runSessionStart(mkWorkspace(t), &buf)
		if strings.Contains(buf.String(), "jwt-secret-value") || (c.want != "" && !strings.Contains(buf.String(), c.want)) ||
			(c.want == "" && strings.Contains(buf.String(), "data: zenify data run")) {
			t.Errorf("%s: session-start output = %q", name, buf.String())
		}
	}
}

// FR-5.3: ZNF_AUTONOMOUS=1 (exactly "1") makes SessionStart point at the autonomous doc,
// even when the bootstrap digest is printed.
func TestSessionStart_AutonomousLine(t *testing.T) {
	zh := t.TempDir()
	t.Setenv("ZENIFY_HOME", zh)
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	want := "autonomous: ZNF_AUTONOMOUS=1 — read " + filepath.Join(zh, "plugin-marketplace", "plugins", "znf", "skills", "_shared", "autonomous.md") + " first; it overrides every human gate in znf skills\n"
	for _, v := range []string{"1", "0", ""} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		digest := filepath.Join(zh, "plugin-marketplace", "plugins", "znf", "skills", "using-zenify-kit")
		if err := os.MkdirAll(digest, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(digest, "BOOTSTRAP.txt"), []byte("DIGEST\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ZNF_AUTONOMOUS", v)
		var buf bytes.Buffer
		runSessionStart(mkWorkspace(t), &buf)
		out := buf.String()
		if !strings.Contains(out, "DIGEST") {
			t.Fatalf("ZNF_AUTONOMOUS=%q: digest not printed: %q", v, out)
		}
		if got := strings.Contains(out, "_shared/autonomous.md"); got != (v == "1") {
			t.Errorf("ZNF_AUTONOMOUS=%q: output = %q", v, out)
		}
		if v == "1" && !strings.Contains(out, want) {
			t.Errorf("ZNF_AUTONOMOUS=1: missing line %q in %q", want, out)
		}
	}
}

func TestSessionStart_FeaturesLine(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	want := "features: github.issues on — znf:ship links a GitHub issue (Closes #N) before opening a PR\n"
	cases := []struct {
		name    string
		overlay *string
		wantOn  bool
	}{
		{"on", ptr("features:\n  github.issues: true\n"), true},
		{"off", ptr("features:\n  github.issues: false\n"), false},
		{"no overlay", nil, false},
		{"broken overlay", ptr("repos: [\n"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := mkWorkspace(t)
			if c.overlay != nil {
				if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte(*c.overlay), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var buf bytes.Buffer
			if rc := runSessionStart(ws, &buf); rc != 0 {
				t.Fatalf("rc = %d", rc)
			}
			out := buf.String()
			if c.wantOn && !strings.Contains(out, want) {
				t.Errorf("missing line %q in %q", want, out)
			}
			if !c.wantOn && strings.Contains(out, "features: github.issues") {
				t.Errorf("unexpected features line in %q", out)
			}
		})
	}
}

// SC-26: the track digest line appears only when the overlay turns track on.
func TestSessionStart_TrackLine(t *testing.T) {
	zh := t.TempDir()
	t.Setenv("ZENIFY_HOME", zh)
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	want := "features: track on — read " + filepath.Join(zh, "plugin-marketplace", "plugins", "znf", "skills", "_shared", "track.md") + " first: cook/fix/hotfix/ship/ci-watch record to zenify track, and znf:ship watches CI after opening a PR (as --watch); next task / backlog → zenify track stats --brief first (track.md#Backlog); plan today → track.md#Daily plan\n"
	cases := []struct {
		name    string
		overlay string
		wantOn  bool
	}{
		{"on", "features:\n  track: true\n", true},
		{"off", "features:\n  track: false\n", false},
		{"github only, track defaults on", "features:\n  github.issues: true\n", true},
		{"github only, track off", "features:\n  github.issues: true\n  track: false\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := mkWorkspace(t)
			if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte(c.overlay), 0o600); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if rc := runSessionStart(ws, &buf); rc != 0 {
				t.Fatalf("rc = %d", rc)
			}
			out := buf.String()
			if got := strings.Contains(out, want); got != c.wantOn {
				t.Errorf("track line present = %v, want %v in %q", got, c.wantOn, out)
			}
		})
	}
}

// SC-35: the onboard reminder shows only with track on and no `onboard · memory` row.
func TestSessionStart_TrackOnboardLine(t *testing.T) {
	zh := t.TempDir()
	t.Setenv("ZENIFY_HOME", zh)
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	want := "track: not onboarded — run the Onboard section of " + filepath.Join(zh, "plugin-marketplace", "plugins", "znf", "skills", "_shared", "track.md") + "\n"
	cases := []struct {
		name    string
		overlay string
		log     *string
		wantOn  bool
	}{
		{"on, no log", "features:\n  track: true\n", nil, true},
		{"on, log without onboard", "features:\n  track: true\n", ptr("2026-11-02T10:00:00Z · backlog · b1a2c3 · repo · - · - · t\n"), true},
		{"on, onboarded", "features:\n  track: true\n", ptr("2026-11-02T10:00:00Z · onboard · memory\n"), false},
		{"off, no log", "features:\n  track: false\n", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := mkWorkspace(t)
			if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte(c.overlay), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.log != nil {
				dir := filepath.Join(ws, ".zenify", "track")
				if err := os.MkdirAll(dir, 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "log.md"), []byte(*c.log), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var buf bytes.Buffer
			if rc := runSessionStart(ws, &buf); rc != 0 {
				t.Fatalf("rc = %d", rc)
			}
			if got := strings.Contains(buf.String(), want); got != c.wantOn {
				t.Errorf("onboard line present = %v, want %v in %q", got, c.wantOn, buf.String())
			}
		})
	}
}

// The onboard check never swallows a bad log: malformed rows and non-ENOENT read
// errors are noted on stderr; stdout carries no onboard line for a read error.
func TestSessionStart_TrackOnboardLogProblems(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	cases := []struct {
		name       string
		setup      func(t *testing.T, logPath string)
		wantStderr string
		wantLine   bool
	}{
		{"malformed line", func(t *testing.T, p string) {
			if err := os.WriteFile(p, []byte("garbage line\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "1 malformed", true},
		{"log.md is a directory", func(t *testing.T, p string) {
			if err := os.Mkdir(p, 0o750); err != nil {
				t.Fatal(err)
			}
		}, "znf track onboard check", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := mkWorkspace(t)
			if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte("features:\n  track: true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(ws, ".zenify", "track")
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			c.setup(t, filepath.Join(dir, "log.md"))
			errFile, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			old := os.Stderr
			os.Stderr = errFile
			var buf bytes.Buffer
			rc := runSessionStart(ws, &buf)
			os.Stderr = old
			if rc != 0 {
				t.Fatalf("rc = %d", rc)
			}
			raw, err := os.ReadFile(errFile.Name())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), c.wantStderr) {
				t.Errorf("stderr %q lacks %q", raw, c.wantStderr)
			}
			if got := strings.Contains(buf.String(), "track: not onboarded"); got != c.wantLine {
				t.Errorf("onboard line present = %v, want %v", got, c.wantLine)
			}
		})
	}
}

func ptr(s string) *string { return &s }

// The session-start digest carries a one-line track summary read from local files only.
func TestSessionStart_TrackSummaryLine(t *testing.T) {
	stubTrackGh(t)
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	now := time.Now()
	today := now.Format("2006-01-02")
	yesterday := now.Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	yesterdayEnd := now.Add(-23 * time.Hour).UTC().Format(time.RFC3339)
	stamp := now.Add(-time.Minute).UTC().Format(time.RFC3339)
	full := strings.Join([]string{
		stamp + " · onboard · memory",
		yesterday + " · start · cook-261104-aaaa · cook · kit · M",
		yesterday + " · start · fix-261104-bbbb · fix · kit · S",
		yesterdayEnd + " · end · fix-261104-bbbb · https://github.com/o/r/pull/7 · - · 0",
		stamp + " · backlog · b-261105-ab12 · kit · S · - · rename helper",
		stamp + " · plan · " + today + " · b-261105-ab12",
	}, "\n") + "\n"
	cases := []struct {
		name string
		log  string
		want string
	}{
		{"all parts", full, "track: 1 carried · plan 0/1 done · 1 PR waiting · 1 backlog\n"},
		{"nothing open", stamp + " · onboard · memory\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := mkWorkspace(t)
			if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte("features:\n  track: true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(ws, ".zenify", "track")
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "log.md"), []byte(c.log), 0o600); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if rc := runSessionStart(ws, &buf); rc != 0 {
				t.Fatalf("rc = %d", rc)
			}
			out := buf.String()
			if c.want == "" {
				if regexp.MustCompile(`(?m)^track: \d`).MatchString(out) {
					t.Errorf("unexpected summary line in %q", out)
				}
				return
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("want %q in %q", c.want, out)
			}
		})
	}
}

// A stale item (started over 7 days ago) whose session still beats is held, not backlog:
// the summary loads sessions and beats like stats does.
func TestSessionStart_TrackSummaryHeldStale(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	t.Setenv("HOME", t.TempDir())
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour).UTC().Format(time.RFC3339)
	stamp := now.Add(-time.Minute).UTC().Format(time.RFC3339)
	ws := mkWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte("features:\n  track: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(ws, ".zenify", "track")
	for _, d := range []string{filepath.Join(dir, "sessions"), filepath.Join(dir, "live")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	log := stamp + " · onboard · memory\n" + old + " · start · cook-261028-aaaa · cook · kit · M\n"
	files := map[string]string{
		filepath.Join(dir, "log.md"):             log,
		filepath.Join(dir, "sessions", "s1.log"): old + " · bind · cook-261028-aaaa\n",
		filepath.Join(dir, "live", "s1.beat"):    "",
	}
	for p, body := range files {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if rc := runSessionStart(ws, &buf); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	if out := buf.String(); !strings.Contains(out, "track: 1 carried\n") {
		t.Fatalf("want only the carried item, got %q", out)
	}
}

// closeDaySessionWS turns a closeDayWS workspace into one SessionStart accepts and onboards its ledger.
func closeDaySessionWS(t *testing.T, now time.Time) string {
	t.Helper()
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	t.Setenv("HOME", t.TempDir())
	ws, _ := closeDayWS(t, now)
	if err := os.WriteFile(filepath.Join(ws, ".zenify", "manifest.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(ws, ".zenify", "track", "log.md")
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	row := now.Add(-time.Minute).UTC().Format(time.RFC3339) + " · onboard · memory\n"
	if err := os.WriteFile(logPath, []byte(row+string(b)), 0o600); err != nil {
		t.Fatal(err)
	}
	return ws
}

// captureStderr runs f with os.Stderr redirected to a file and returns what was written.
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	fh, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = fh
	defer func() { os.Stderr = old }()
	f()
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(fh.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// FR-2.4: the first session of a new day prints the previous day's report before the track line.
func TestSessionStart_TrackCloseDay(t *testing.T) {
	now := time.Now()
	ws := closeDaySessionWS(t, now)
	var buf bytes.Buffer
	if rc := runSessionStart(ws, &buf); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	out := buf.String()
	i := strings.Index(out, "# Track day close:")
	f := strings.Index(out, "features: track on")
	if i < 0 || f < 0 || i < f {
		t.Fatalf("want the report after the features line, got %q", out)
	}
	if j := strings.Index(out, "\ntrack: "); j >= 0 && j < i {
		t.Errorf("summary line printed before the report in %q", out)
	}
	if _, err := os.Stat(filepath.Join(ws, ".zenify", "track", "day.closed")); err != nil {
		t.Errorf("day.closed missing: %v", err)
	}
}

// SC-7: a held log lock never fails SessionStart; the error is a note and the day stays open.
func TestSessionStart_TrackCloseDayLockHeld(t *testing.T) {
	now := time.Now()
	ws := closeDaySessionWS(t, now)
	dir := filepath.Join(ws, ".zenify", "track")
	unlock, err := lockTrackLog(filepath.Join(dir, "log.md"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()
	oldT := trackLockTimeout
	trackLockTimeout = 100 * time.Millisecond
	t.Cleanup(func() { trackLockTimeout = oldT })
	var buf bytes.Buffer
	rc := -1
	stderr := captureStderr(t, func() { rc = runSessionStart(ws, &buf) })
	if rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	if !strings.Contains(stderr, "track close-day:") {
		t.Errorf("want a close-day note in stderr, got %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "day.closed")); !os.IsNotExist(err) {
		t.Errorf("day.closed must be absent: %v", err)
	}
}

// stubTrackGh keeps close-day off the real gh during a SessionStart test.
func stubTrackGh(t *testing.T) {
	t.Helper()
	oldM, oldS, oldT := trackMerged, trackPRStatus, trackPRTitle
	trackMerged = func(string) (string, error) { return "", nil }
	trackPRStatus = func(string) (trackstats.PRStatus, error) { return trackstats.PRStatus{}, nil }
	trackPRTitle = func(string) (string, error) { return "Title", nil }
	t.Cleanup(func() { trackMerged, trackPRStatus, trackPRTitle = oldM, oldS, oldT })
}

// SessionStart close-day makes no gh call: PR state comes from pr-status.json.
func TestSessionStart_TrackCloseDayNoGh(t *testing.T) {
	now := time.Now()
	ws := closeDaySessionWS(t, now)
	dir := filepath.Join(ws, ".zenify", "track")
	st := `{"` + closeDayYPR + `":{"url":"` + closeDayYPR + `","repo":"o/r","number":501,"ci":"success","review":"-","ready":true}}`
	if err := os.WriteFile(filepath.Join(dir, "pr-status.json"), []byte(st), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	oldM, oldS, oldT, oldG := trackMerged, trackPRStatus, trackPRTitle, trackGhSearch
	trackMerged = func(string) (string, error) { calls.Add(1); return "", nil }
	trackPRStatus = func(string) (trackstats.PRStatus, error) { calls.Add(1); return trackstats.PRStatus{}, nil }
	trackPRTitle = func(string) (string, error) { calls.Add(1); return "", nil }
	trackGhSearch = func(string, string) ([]trackstats.Issue, error) { calls.Add(1); return nil, nil }
	t.Cleanup(func() { trackMerged, trackPRStatus, trackPRTitle, trackGhSearch = oldM, oldS, oldT, oldG })
	var buf bytes.Buffer
	if rc := runSessionStart(ws, &buf); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	out := buf.String()
	if !strings.Contains(out, "# Track day close:") || !strings.Contains(out, closeDayYPR+" ready to merge") || !strings.Contains(out, "note: PR status from cache") {
		t.Fatalf("want the report with the cached PR state, got %q", out)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("SessionStart made %d gh calls", n)
	}
}

// The hook-side reader copies the cached Plane items too, and never calls Plane.
func TestLocalTrackInput_CopiesPlaneFromCache(t *testing.T) {
	f := newFakeTrackPlane(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "log.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	item := trackstats.PlaneItem{Key: "ZEN-288", URL: "https://plane.example/zenify/browse/ZEN-288/", Title: "cached", CreatedAt: now.Add(-24 * time.Hour).UTC()}
	if err := writeBacklogCache(filepath.Join(dir, backlogCache), backlogCacheFile{FetchedAt: now.UTC(), Plane: []trackstats.PlaneItem{item}}); err != nil {
		t.Fatal(err)
	}
	in, err := localTrackInput(dir, dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if in.Plane == nil {
		t.Fatal("Input.Plane is nil")
	}
	got, err := in.Plane()
	if err != nil || len(got) != 1 || got[0].URL != item.URL || got[0].Title != "cached" || !got[0].CreatedAt.Equal(item.CreatedAt) {
		t.Fatalf("plane = %+v, %v", got, err)
	}
	if f.count() != 0 {
		t.Fatalf("localTrackInput called Plane %d times", f.count())
	}
}

// FR-10.7: the infra line appears only with the feature on AND a devbox state.
func TestSessionStart_InfraLine(t *testing.T) {
	t.Setenv("ZENIFY_HOME", "")
	t.Setenv("ZENIFY_NO_UPDATE_CHECK", "1")
	t.Setenv("ZNF_AUTONOMOUS", "")
	const want = "features: infra on — devbox zenify.test, 1 env (x); znf:run deploys to https://web-<slug>.zenify.test\n"
	cases := []struct {
		name     string
		overlay  string
		state    bool
		envApps  func(context.Context) ([]string, error)
		want     string
		wantNone bool
	}{
		{"on with state", "features:\n  infra: true\n", true,
			func(context.Context) ([]string, error) { return []string{"env-base", "env-x"}, nil }, want, false},
		{"off", "features:\n  infra: false\n", true,
			func(context.Context) ([]string, error) { return []string{"env-x"}, nil }, "", true},
		{"on without state", "features:\n  infra: true\n", false,
			func(context.Context) ([]string, error) { return []string{"env-x"}, nil }, "", true},
		{"kubectl error", "features:\n  infra: true\n", true,
			func(context.Context) ([]string, error) { return nil, errors.New("kubectl missing") },
			"features: infra on — devbox zenify.test, ? env; znf:run deploys to https://web-<slug>.zenify.test\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			if c.state {
				if err := infra.SaveState(home, &infra.State{Domain: "zenify.test"}); err != nil {
					t.Fatal(err)
				}
			}
			old := sessionInfraEnvApps
			sessionInfraEnvApps = c.envApps
			t.Cleanup(func() { sessionInfraEnvApps = old })
			ws := mkWorkspace(t)
			if err := os.WriteFile(filepath.Join(ws, ".zenify-overlay.yaml"), []byte(c.overlay), 0o600); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if rc := runSessionStart(ws, &buf); rc != 0 {
				t.Fatalf("rc = %d", rc)
			}
			out := buf.String()
			if c.wantNone && strings.Contains(out, "features: infra") {
				t.Errorf("unexpected infra line in %q", out)
			}
			if !c.wantNone && !strings.Contains(out, c.want) {
				t.Errorf("missing %q in %q", c.want, out)
			}
		})
	}
}
