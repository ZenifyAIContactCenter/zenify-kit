package uiverify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// fakeRunGit builds a Deps.RunGit that returns canned output keyed by the
// joined args, so tests never depend on a real git binary.
func fakeRunGit(t *testing.T, responses map[string]string) func(dir string, args ...string) (string, error) {
	t.Helper()
	return func(_ string, args ...string) (string, error) {
		key := strings.Join(args, " ")
		if out, ok := responses[key]; ok {
			return out, nil
		}
		// hash-object --stdin carries its content as the trailing arg
		// (see Fingerprint's doc comment) — match on the prefix only.
		if len(args) >= 2 && args[0] == "hash-object" && args[1] == "--stdin" {
			if out, ok := responses["hash-object --stdin"]; ok {
				return out, nil
			}
		}
		t.Fatalf("unexpected git call: %v", args)
		return "", nil
	}
}

func TestRenderSet_PathTable(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"src/App.tsx", true},
		{"main.go", false},
		{"src/pages/x.ts", true},
		{"x.css", true},
		{"internal/uiverify/uiverify.go", false},
		{"src/components/Button.jsx", true},
		// Test files render nothing a person sees, even under a UI directory.
		{"hooks/config.test.tsx", false},
		{"src/components/Button.test.jsx", false},
		{"src/pages/list.spec.tsx", false},
		{"src/components/__tests__/Button.jsx", false},
		{"src/components/testing/Grid.tsx", true},
		// Python repos (lumi-agent): a directory NAME ending in view/page/component is not a UI dir.
		{"svc_comment_review/app/x.py", false},
		{"svc_comment_review/app/models.py", false},
		{"app/docs_pages/index.html", false},
		{"docs/v4-comment-review/plan.md", false},
		{"app/services/pages/export.py", false},
		{"app/views/render.py", false},
		{"src/review/index.ts", false},
		// Front-end files under an anchored UI directory still render.
		{"frontend/src/views/Home.vue", true},
		{"src/views/home.html", true},
		{"admin/pages/index.js", true},
		{"app/views/page.jinja2", true},
		{"app/templates/views/page.j2", true},
	}
	var diffNames []string
	for _, c := range cases {
		diffNames = append(diffNames, c.path)
	}
	runGit := fakeRunGit(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": strings.Join(diffNames, "\n"),
		"-c core.quotePath=false status --porcelain -uall":               "",
	})
	got, err := RenderSet(Deps{RunGit: runGit}, "/repo", "origin/staging")
	if err != nil {
		t.Fatal(err)
	}
	gotSet := map[string]bool{}
	for _, p := range got {
		gotSet[p] = true
	}
	for _, c := range cases {
		if gotSet[c.path] != c.want {
			t.Errorf("path %q: got %v, want %v (renderSet=%v)", c.path, gotSet[c.path], c.want, got)
		}
	}
}

func TestRenderSet_UnionsWorkingTree(t *testing.T) {
	runGit := fakeRunGit(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "main.go",
		"-c core.quotePath=false status --porcelain -uall":               "?? src/pages/new.tsx\n M src/components/Old.jsx\n",
	})
	got, err := RenderSet(Deps{RunGit: runGit}, "/repo", "origin/staging")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"src/components/Old.jsx", "src/pages/new.tsx"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestWaiver(t *testing.T) {
	runGit := fakeRunGit(t, map[string]string{
		"diff origin/staging..HEAD": "some diff\nznf:ui-verify-ok: layout unchanged, only copy\n",
		"diff HEAD":                 "",
	})
	reason, ok := Waiver(Deps{RunGit: runGit}, "/repo", "origin/staging")
	if !ok {
		t.Fatal("expected waiver found")
	}
	if reason != "layout unchanged, only copy" {
		t.Errorf("reason = %q", reason)
	}

	runGitNone := fakeRunGit(t, map[string]string{
		"diff origin/staging..HEAD": "some diff\nno marker here\n",
		"diff HEAD":                 "still nothing\n",
	})
	if _, ok := Waiver(Deps{RunGit: runGitNone}, "/repo", "origin/staging"); ok {
		t.Fatal("expected no waiver")
	}
}

func TestWaiver_FoundInWorkingTree(t *testing.T) {
	runGit := fakeRunGit(t, map[string]string{
		"diff origin/staging..HEAD": "committed diff, no marker\n",
		"diff HEAD":                 "uncommitted\nznf:ui-verify-ok: wip\n",
	})
	reason, ok := Waiver(Deps{RunGit: runGit}, "/repo", "origin/staging")
	if !ok || reason != "wip" {
		t.Errorf("got reason=%q ok=%v", reason, ok)
	}
}

func writeTempScreenshot(t *testing.T, dir, name string, size int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	data := make([]byte, size)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func stubDeps(fp string) Deps {
	return Deps{
		RunGit: func(_ string, args ...string) (string, error) {
			// Any git call for Fingerprint's purposes returns a fixed
			// hash-object output; other calls return empty.
			if len(args) >= 1 && args[0] == "hash-object" {
				return fp, nil
			}
			return "x", nil
		},
		Now: func() time.Time { return time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC) },
	}
}

func TestRecord_Success(t *testing.T) {
	repo := t.TempDir()
	src := writeTempScreenshot(t, t.TempDir(), "shot.png", 128)
	d := stubDeps("abc1234567")

	s := Screen{Screen: "home", Verdict: "pass", Measurement: Measurement{ChildRight: 1, ContainerRight: 2, PaddingRight: 3}}
	if err := Record(d, repo, s, src); err != nil {
		t.Fatal(err)
	}

	destPath := filepath.Join(repo, ".znf", "ui-verify", "abc1234567-home.png")
	if info, err := os.Stat(destPath); err != nil || info.Size() != 128 {
		t.Fatalf("screenshot not copied to %s: %v", destPath, err)
	}
	giPath := filepath.Join(repo, ".znf", "ui-verify", ".gitignore")
	if b, err := os.ReadFile(giPath); err != nil || string(b) != "*\n" {
		t.Fatalf(".gitignore = %q, err=%v", b, err)
	}

	artPath := filepath.Join(repo, ".znf", "ui-verify", "abc1234567.json")
	b, err := os.ReadFile(artPath)
	if err != nil {
		t.Fatal(err)
	}
	var art Artifact
	if err := json.Unmarshal(b, &art); err != nil {
		t.Fatal(err)
	}
	if len(art.Screens) != 1 || art.Screens[0].Screen != "home" {
		t.Fatalf("artifact = %+v", art)
	}
	if art.Screens[0].Screenshot != "abc1234567-home.png" {
		t.Errorf("screenshot field = %q", art.Screens[0].Screenshot)
	}
}

func TestRecord_Reject0Byte(t *testing.T) {
	repo := t.TempDir()
	src := writeTempScreenshot(t, t.TempDir(), "empty.png", 0)
	d := stubDeps("abc1234567")

	err := Record(d, repo, Screen{Screen: "home"}, src)
	if err == nil {
		t.Fatal("expected error for 0-byte screenshot")
	}
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("code = %d, want BadArgs", exitcode.Code(err))
	}
	artPath := filepath.Join(repo, ".znf", "ui-verify", "abc1234567.json")
	if _, err := os.Stat(artPath); !os.IsNotExist(err) {
		t.Errorf("artifact json should not be created, err=%v", err)
	}
}

func TestRecord_RejectMissingSrc(t *testing.T) {
	repo := t.TempDir()
	d := stubDeps("abc1234567")
	err := Record(d, repo, Screen{Screen: "home"}, filepath.Join(t.TempDir(), "nope.png"))
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("code = %d, want BadArgs", exitcode.Code(err))
	}
}

func TestRecord_Upsert(t *testing.T) {
	repo := t.TempDir()
	srcDir := t.TempDir()
	d := stubDeps("abc1234567")

	src1 := writeTempScreenshot(t, srcDir, "s1.png", 64)
	if err := Record(d, repo, Screen{Screen: "home", Verdict: "pass"}, src1); err != nil {
		t.Fatal(err)
	}
	src2 := writeTempScreenshot(t, srcDir, "s2.png", 64)
	if err := Record(d, repo, Screen{Screen: "detail", Verdict: "pass"}, src2); err != nil {
		t.Fatal(err)
	}

	artPath := filepath.Join(repo, ".znf", "ui-verify", "abc1234567.json")
	readArt := func() Artifact {
		b, err := os.ReadFile(artPath)
		if err != nil {
			t.Fatal(err)
		}
		var art Artifact
		if err := json.Unmarshal(b, &art); err != nil {
			t.Fatal(err)
		}
		return art
	}
	art := readArt()
	if len(art.Screens) != 2 {
		t.Fatalf("expected 2 screens, got %d: %+v", len(art.Screens), art.Screens)
	}

	// Re-record "home" with a different verdict — still 2 entries, updated.
	src3 := writeTempScreenshot(t, srcDir, "s3.png", 64)
	if err := Record(d, repo, Screen{Screen: "home", Verdict: "fail"}, src3); err != nil {
		t.Fatal(err)
	}
	art = readArt()
	if len(art.Screens) != 2 {
		t.Fatalf("expected still 2 screens after upsert, got %d: %+v", len(art.Screens), art.Screens)
	}
	var homeVerdict string
	for _, s := range art.Screens {
		if s.Screen == "home" {
			homeVerdict = s.Verdict
		}
	}
	if homeVerdict != "fail" {
		t.Errorf("home verdict = %q, want fail (upsert should replace)", homeVerdict)
	}
}

func writeArtifact(t *testing.T, repo, fp string, art Artifact) {
	t.Helper()
	dir := filepath.Join(repo, ".znf", "ui-verify")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(art)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fp+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestValidate_Ok(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".znf", "ui-verify")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte{1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	writeArtifact(t, repo, "fp1", Artifact{
		FP:      "fp1",
		Screens: []Screen{{Screen: "home", Screenshot: "shot.png", Verdict: "pass"}},
	})
	n, ok := Validate(repo, "fp1")
	if !ok || n != 1 {
		t.Errorf("n=%d ok=%v, want 1 true", n, ok)
	}
}

// A failing verdict never satisfies check: any non-pass screen makes the artifact invalid.
func TestValidate_Verdicts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		verdicts []string
		ok       bool
	}{
		{"all pass", []string{"pass", "pass"}, true},
		{"one fail among passes", []string{"pass", "fail", "pass"}, false},
		{"single fail", []string{"fail"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			dir := filepath.Join(repo, ".znf", "ui-verify")
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte{1}, 0o600); err != nil {
				t.Fatal(err)
			}
			var screens []Screen
			for i, v := range tc.verdicts {
				screens = append(screens, Screen{Screen: "s" + strconv.Itoa(i), Screenshot: "shot.png", Verdict: v})
			}
			writeArtifact(t, repo, "fp1", Artifact{FP: "fp1", Screens: screens})
			if _, ok := Validate(repo, "fp1"); ok != tc.ok {
				t.Errorf("ok=%v, want %v", ok, tc.ok)
			}
		})
	}
}

func TestValidate_MissingScreenshot(t *testing.T) {
	repo := t.TempDir()
	writeArtifact(t, repo, "fp1", Artifact{
		FP:      "fp1",
		Screens: []Screen{{Screen: "home", Screenshot: "missing.png", Verdict: "pass"}},
	})
	_, ok := Validate(repo, "fp1")
	if ok {
		t.Error("expected !ok when screenshot file is missing")
	}
}

func TestValidate_MissingJSON(t *testing.T) {
	repo := t.TempDir()
	n, ok := Validate(repo, "nope")
	if ok || n != 0 {
		t.Errorf("n=%d ok=%v, want 0 false", n, ok)
	}
}

// checkDeps builds Deps whose RunGit answers RenderSet/Waiver/Fingerprint
// calls from a fixed table, keyed by joined args.
func checkDeps(t *testing.T, table map[string]string, fp string) Deps {
	t.Helper()
	return Deps{
		RunGit: func(_ string, args ...string) (string, error) {
			key := strings.Join(args, " ")
			if out, ok := table[key]; ok {
				return out, nil
			}
			if len(args) >= 2 && args[0] == "hash-object" && args[1] == "--stdin" {
				return fp, nil
			}
			return "", nil
		},
	}
}

func TestCheck_SC1_NotRequired(t *testing.T) {
	repo := t.TempDir()
	d := checkDeps(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "main.go\nREADME.md",
		"-c core.quotePath=false status --porcelain -uall":               "",
	}, "fp000")
	state, _, err := Check(d, repo, "origin/staging")
	if state != "not_required" || err != nil {
		t.Errorf("state=%q err=%v", state, err)
	}
}

func TestCheck_SC2_Waived(t *testing.T) {
	repo := t.TempDir()
	d := checkDeps(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
		"-c core.quotePath=false status --porcelain -uall":               "",
		"diff origin/staging..HEAD":                                      "znf:ui-verify-ok: reviewed manually",
		"diff HEAD":                                                      "",
	}, "fp000")
	state, msg, err := Check(d, repo, "origin/staging")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(state, "waived:") || !strings.Contains(msg, "reviewed manually") {
		t.Errorf("state=%q msg=%q", state, msg)
	}
}

func TestCheck_SC3_Verified(t *testing.T) {
	repo := t.TempDir()
	fp := "fpverified"
	dir := filepath.Join(repo, ".znf", "ui-verify")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte{1}, 0o600); err != nil {
		t.Fatal(err)
	}
	writeArtifact(t, repo, fp, Artifact{FP: fp, Screens: []Screen{{Screen: "home", Screenshot: "shot.png", Verdict: "pass"}}})

	d := checkDeps(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
		"-c core.quotePath=false status --porcelain -uall":               "",
		"diff origin/staging..HEAD":                                      "",
		"diff HEAD":                                                      "",
	}, fp)
	state, _, err := Check(d, repo, "origin/staging")
	if state != "verified" || err != nil {
		t.Errorf("state=%q err=%v", state, err)
	}
}

func TestCheck_SC4_RequiredMissingArtifact(t *testing.T) {
	repo := t.TempDir()
	d := checkDeps(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
		"-c core.quotePath=false status --porcelain -uall":               "",
		"diff origin/staging..HEAD":                                      "",
		"diff HEAD":                                                      "",
	}, "fpmissing")
	state, _, err := Check(d, repo, "origin/staging")
	if state != "required" {
		t.Errorf("state=%q, want required", state)
	}
	if exitcode.Code(err) != exitcode.Fail {
		t.Errorf("code=%d, want Fail", exitcode.Code(err))
	}
}

func TestCheck_SC5_RequiredInvalidArtifact(t *testing.T) {
	repo := t.TempDir()
	fp := "fpinvalid1"
	writeArtifact(t, repo, fp, Artifact{FP: fp, Screens: []Screen{{Screen: "home", Screenshot: "missing.png", Verdict: "pass"}}})

	d := checkDeps(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
		"-c core.quotePath=false status --porcelain -uall":               "",
		"diff origin/staging..HEAD":                                      "",
		"diff HEAD":                                                      "",
	}, fp)
	state, _, err := Check(d, repo, "origin/staging")
	if state != "required" || exitcode.Code(err) != exitcode.Fail {
		t.Errorf("state=%q err=%v", state, err)
	}
}

func TestCheck_SC6_FPMismatchIsRequired(t *testing.T) {
	repo := t.TempDir()
	// A valid artifact exists, but for a DIFFERENT fp than what Fingerprint
	// now computes (working tree changed since the artifact was recorded).
	oldFP := "fpold000001"
	dir := filepath.Join(repo, ".znf", "ui-verify")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte{1}, 0o600); err != nil {
		t.Fatal(err)
	}
	writeArtifact(t, repo, oldFP, Artifact{FP: oldFP, Screens: []Screen{{Screen: "home", Screenshot: "shot.png", Verdict: "pass"}}})

	newFP := "fpnew000002"
	d := checkDeps(t, map[string]string{
		"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
		"-c core.quotePath=false status --porcelain -uall":               "",
		"diff origin/staging..HEAD":                                      "",
		"diff HEAD":                                                      "",
	}, newFP)
	state, _, err := Check(d, repo, "origin/staging")
	if state != "required" || exitcode.Code(err) != exitcode.Fail {
		t.Errorf("state=%q err=%v, want required/Fail on fp mismatch", state, err)
	}
}

func TestFingerprint_ConcatenatesAndTruncates(t *testing.T) {
	var gotHashInput string
	runGit := func(_ string, args ...string) (string, error) {
		switch {
		case len(args) >= 2 && args[0] == "rev-parse" && args[1] == "HEAD":
			return "headsha\n", nil
		case len(args) >= 2 && args[0] == "diff" && args[1] == "HEAD":
			return "diffcontent\n", nil
		case len(args) >= 1 && args[0] == "status":
			return "statuscontent\n", nil
		case len(args) >= 2 && args[0] == "hash-object" && args[1] == "--stdin":
			gotHashInput = args[2]
			return "0123456789abcdef", nil
		}
		t.Fatalf("unexpected call: %v", args)
		return "", nil
	}
	fp, err := Fingerprint(Deps{RunGit: runGit}, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if fp != "0123456789" {
		t.Errorf("fp = %q, want first 10 chars", fp)
	}
	want := "headsha\n" + "diffcontent\n" + "statuscontent\n"
	if gotHashInput != want {
		t.Errorf("hash input = %q, want %q", gotHashInput, want)
	}
}

// A route-shaped screen name ("chat/room") must not become a path segment of
// the screenshot file: the copy failed with "no such file or directory".
func TestRecord_ScreenNameWithSlash(t *testing.T) {
	repo := t.TempDir()
	src := writeTempScreenshot(t, t.TempDir(), "shot.png", 16)
	d := stubDeps("abc1234567")

	if err := Record(d, repo, Screen{Screen: "chat/room", Verdict: "pass"}, src); err != nil {
		t.Fatal(err)
	}
	if err := Record(d, repo, Screen{Screen: "chat-room", Verdict: "pass"}, src); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(repo, ".znf", "ui-verify", "abc1234567.json"))
	if err != nil {
		t.Fatal(err)
	}
	var art Artifact
	if err := json.Unmarshal(b, &art); err != nil {
		t.Fatal(err)
	}
	if len(art.Screens) != 2 || art.Screens[0].Screen != "chat/room" || art.Screens[0].Screenshot == art.Screens[1].Screenshot {
		t.Fatalf("screens must be distinct files: %+v", art.Screens)
	}
	for _, sc := range art.Screens {
		if strings.Contains(sc.Screenshot, "/") {
			t.Fatalf("screenshot name has a path separator: %q", sc.Screenshot)
		}
		if _, err := os.Stat(filepath.Join(repo, ".znf", "ui-verify", sc.Screenshot)); err != nil {
			t.Fatalf("screenshot not written flat: %v", err)
		}
	}
}

func TestCheckBlockedTable(t *testing.T) {
	const reason = "deps_auth_failed:contact-center-hub"
	rows := []struct {
		name       string
		artifact   string // "" none, else the recorded verdict
		blocked    bool
		blockedFP  string // fp the blocked record was written under
		wantState  string
		wantErrNil bool
	}{
		{"artifact only", "pass", false, "", "verified", true},
		{"blocked only, fp matches", "", true, "fpcurrent1", "infra-blocked: " + reason, true},
		{"artifact wins over blocked", "pass", true, "fpcurrent1", "verified", true},
		// A measured FAIL is never laundered into infra-blocked (exit 0) by a blocked record.
		{"fail artifact ignores blocked", "fail", true, "fpcurrent1", "required", false},
		{"blocked recorded for an older fp", "", true, "fpolder001", "required", false},
		{"neither", "", false, "", "required", false},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			repo := t.TempDir()
			const cur = "fpcurrent1"
			// The blocked record goes first: RecordBlocked refuses once a non-pass artifact exists.
			if r.blocked {
				if _, err := RecordBlocked(stubDeps(r.blockedFP), repo, reason); err != nil {
					t.Fatal(err)
				}
			}
			if r.artifact != "" {
				dir := filepath.Join(repo, ".znf", "ui-verify")
				if err := os.MkdirAll(dir, 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte{1}, 0o600); err != nil {
					t.Fatal(err)
				}
				writeArtifact(t, repo, cur, Artifact{FP: cur, Screens: []Screen{{Screen: "home", Screenshot: "shot.png", Verdict: r.artifact}}})
			}
			d := checkDeps(t, map[string]string{
				"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
			}, cur)
			state, msg, err := Check(d, repo, "origin/staging")
			if state != r.wantState {
				t.Errorf("state=%q, want %q", state, r.wantState)
			}
			if (err == nil) != r.wantErrNil {
				t.Errorf("err=%v, wantErrNil=%v", err, r.wantErrNil)
			}
			if r.wantState != "required" && r.wantState != "verified" && msg != r.wantState {
				t.Errorf("msg=%q, want %q", msg, r.wantState)
			}
		})
	}
}

func TestRecordBlocked_WritesIgnoredJSON(t *testing.T) {
	repo := t.TempDir()
	fp, err := RecordBlocked(stubDeps("fpblocked1"), repo, "app_wont_start")
	if err != nil || fp != "fpblocked1" {
		t.Fatalf("fp=%q err=%v", fp, err)
	}
	b, rerr := os.ReadFile(filepath.Join(repo, ".znf", "ui-verify", "fpblocked1.blocked.json"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, want := range []string{`"fp": "fpblocked1"`, `"reason": "app_wont_start"`, `"recorded_at": "2026-09-16T12:00:00Z"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("blocked.json missing %s: %s", want, b)
		}
	}
	gi, gerr := os.ReadFile(filepath.Join(repo, ".znf", "ui-verify", ".gitignore"))
	if gerr != nil || string(gi) != "*\n" {
		t.Errorf("gitignore = %q err=%v", gi, gerr)
	}
}

// A non-pass artifact for the current fp means the UI was measured and is wrong:
// blocked is refused, so the FAIL cannot become an infra-blocked exit 0.
func TestRecordBlocked_RefusedAfterFailVerdict(t *testing.T) {
	repo := t.TempDir()
	writeArtifact(t, repo, "fpfail0001", Artifact{FP: "fpfail0001", Screens: []Screen{
		{Screen: "a", Screenshot: "a.png", Verdict: "pass"},
		{Screen: "b", Screenshot: "b.png", Verdict: "fail"},
	}})
	_, err := RecordBlocked(stubDeps("fpfail0001"), repo, "app_wont_start")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("err=%v code=%d, want BadArgs", err, exitcode.Code(err))
	}
	if _, serr := os.Stat(filepath.Join(repo, ".znf", "ui-verify", "fpfail0001.blocked.json")); !os.IsNotExist(serr) {
		t.Fatalf("blocked.json written after a fail verdict: %v", serr)
	}
	// An all-pass artifact (or one for another fp) does not refuse.
	if _, err := RecordBlocked(stubDeps("fpother001"), repo, "app_wont_start"); err != nil {
		t.Fatalf("other fp: %v", err)
	}
}

// A verifier FAIL records `--verdict fail`: on an fp that already holds a PASS
// artifact or a blocked record, check must then say required, never verified
// or infra-blocked.
func TestRecordFail_OverridesPassAndBlocked(t *testing.T) {
	const cur = "fpcurrent1"
	pass := Screen{Screen: "home", Verdict: "pass", Measurement: Measurement{ChildRight: 1, ContainerRight: 2, PaddingRight: 3}}
	for _, tc := range []struct {
		name       string
		prior      func(t *testing.T, repo, shot string)
		failScreen string
	}{
		{"pass then fail, same screen", func(t *testing.T, repo, shot string) {
			if err := Record(stubDeps(cur), repo, pass, shot); err != nil {
				t.Fatal(err)
			}
		}, "home"},
		{"pass then fail, other screen", func(t *testing.T, repo, shot string) {
			if err := Record(stubDeps(cur), repo, pass, shot); err != nil {
				t.Fatal(err)
			}
		}, "deals"},
		{"blocked then fail", func(t *testing.T, repo, _ string) {
			if _, err := RecordBlocked(stubDeps(cur), repo, "app_wont_start"); err != nil {
				t.Fatal(err)
			}
		}, "home"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			shot := writeTempScreenshot(t, t.TempDir(), "shot.png", 16)
			tc.prior(t, repo, shot)
			fail := Screen{Screen: tc.failScreen, Verdict: "fail", Measurement: Measurement{ChildRight: 9, ContainerRight: 2, PaddingRight: 3}}
			if err := Record(stubDeps(cur), repo, fail, shot); err != nil {
				t.Fatalf("Record(fail) = %v", err)
			}
			d := checkDeps(t, map[string]string{
				"-c core.quotePath=false diff --name-only origin/staging...HEAD": "src/App.tsx",
			}, cur)
			state, _, err := Check(d, repo, "origin/staging")
			if state != "required" || err == nil {
				t.Fatalf("state=%q err=%v, want required with an error", state, err)
			}
		})
	}
}
