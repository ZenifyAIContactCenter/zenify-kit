package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/agentseat"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/brokerclient"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

func agentHomeFor(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	saved := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = saved })
	return home
}

func mcpResult(text string, isErr bool) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}})
	return string(b)
}

// seatServer answers /mcp/zenie per tool name and records each call.
func seatServer(t *testing.T, replies map[string]string) (mp string, calls *[]map[string]any) {
	t.Helper()
	calls = &[]map[string]any{}
	mp, _ = brokerFixture(t, map[string]http.HandlerFunc{"/mcp/zenie": func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		*calls = append(*calls, map[string]any{"tool": req.Params.Name, "args": req.Params.Arguments})
		_, _ = w.Write([]byte(replies[req.Params.Name]))
	}})
	return mp, calls
}

func TestAgentRegisterWritesSecretFile(t *testing.T) {
	home := agentHomeFor(t)
	mp, calls := seatServer(t, map[string]string{"seat_register": mcpResult(`{"machine_id":"m_ab","machine_secret":"topsecret"}`, false)})
	out, _, err := execCmd(newAgentCmd(), "register", "--name", "laptop", "--manifest", mp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "topsecret") {
		t.Fatalf("secret printed: %q", out)
	}
	m, ok, err := agentseat.Load(home)
	if err != nil || !ok || m.ID != "m_ab" || m.Secret != "topsecret" || m.Name != "laptop" {
		t.Fatalf("machine=%+v ok=%v err=%v", m, ok, err)
	}
	fi, _ := os.Stat(filepath.Join(agentseat.Dir(home), "machine.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
	if len(*calls) != 1 || (*calls)[0]["tool"] != "seat_register" {
		t.Fatalf("calls = %v", *calls)
	}
	// A second register is refused before it reaches zenie.
	_, _, err = execCmd(newAgentCmd(), "register", "--manifest", mp)
	if err == nil || !strings.Contains(err.Error(), "unregister") || len(*calls) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(*calls))
	}
}

func TestAgentRegisterRefusal(t *testing.T) {
	home := agentHomeFor(t)
	mp, _ := seatServer(t, map[string]string{"seat_register": mcpResult("seat_limit: full", true)})
	_, _, err := execCmd(newAgentCmd(), "register", "--name", "x", "--manifest", mp)
	if err == nil || !strings.Contains(err.Error(), "seat_limit") {
		t.Fatalf("err = %v", err)
	}
	if _, ok, _ := agentseat.Load(home); ok {
		t.Fatal("a machine file was written")
	}
}

func TestAgentUnregisterPauseResume(t *testing.T) {
	home := agentHomeFor(t)
	_ = agentseat.Save(home, agentseat.Machine{ID: "m_1", Secret: "sec", Name: "n"})
	ok := mcpResult(`{"ok":true}`, false)
	mp, calls := seatServer(t, map[string]string{"seat_pause": ok, "seat_unregister": ok})
	for _, sub := range []string{"pause", "resume"} {
		if _, _, err := execCmd(newAgentCmd(), sub, "--manifest", mp); err != nil {
			t.Fatal(err)
		}
	}
	args := (*calls)[0]["args"].(map[string]any)
	if args["paused"] != true || args["machine_id"] != "m_1" || args["machine_secret"] != "sec" {
		t.Fatalf("pause args = %v", args)
	}
	if (*calls)[1]["args"].(map[string]any)["paused"] != false {
		t.Fatalf("resume args = %v", (*calls)[1]["args"])
	}
	if _, _, err := execCmd(newAgentCmd(), "unregister", "--manifest", mp); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := agentseat.Load(home); found {
		t.Fatal("machine.json still there")
	}
	if _, _, err := execCmd(newAgentCmd(), "pause", "--manifest", mp); err == nil {
		t.Fatal("pause without a seat must fail")
	}
}

func TestAgentUnregisterGoneSeatStillClearsFile(t *testing.T) {
	home := agentHomeFor(t)
	_ = agentseat.Save(home, agentseat.Machine{ID: "m_1", Secret: "sec", Name: "n"})
	mp, _ := seatServer(t, map[string]string{"seat_unregister": mcpResult("machine_auth: unknown machine", true)})
	if _, _, err := execCmd(newAgentCmd(), "unregister", "--manifest", mp); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := agentseat.Load(home); found {
		t.Fatal("machine.json still there")
	}
}

func TestAgentStatusHidesSecret(t *testing.T) {
	home := agentHomeFor(t)
	out, _, err := execCmd(newAgentCmd(), "status")
	if err != nil || !strings.Contains(out, "not registered") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	_ = agentseat.Save(home, agentseat.Machine{ID: "m_9", Secret: "hunter2", Name: "box"})
	_ = agentseat.SaveState(home, agentseat.State{Polling: true, Sandbox: "off (apparmor)", RunID: "r7", Worktree: "/w/x", UpdatedAt: time.Now()})
	out, _, err = execCmd(newAgentCmd(), "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"box", "m_9", "polling:  yes", "off (apparmor)", "r7", "tmux attach -t zenie-r7"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "hunter2") {
		t.Fatalf("secret printed:\n%s", out)
	}
}

func TestAgentReportWritesReportJSON(t *testing.T) {
	out := t.TempDir()
	awaitHome := t.TempDir()
	t.Setenv("ZENIFY_HOME", awaitHome)
	t.Setenv("ZNF_OUT", out)
	savedPR, savedHead := reportPR, reportHead
	reportPR = func(dir string) (agentseat.PRInfo, bool, error) {
		if dir != "/wt" {
			t.Errorf("gh ran in %q, want the hook's cwd", dir)
		}
		return agentseat.PRInfo{Number: 5, HeadSHA: "abc", URL: "https://github.com/o/zenie/pull/5"}, true, nil
	}
	reportHead = func(string) (string, error) { return "abc", nil }
	t.Cleanup(func() { reportPR, reportHead = savedPR, savedHead })
	if err := os.WriteFile(filepath.Join(out, "summary.json"), []byte(`{"cause":"c","fix":"f"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newAgentCmd()
	cmd.SetIn(strings.NewReader(`{"session_id":"s-1","transcript_path":"","cwd":"/wt","last_assistant_message":"done"}`))
	if _, _, err := execCmd(cmd, "report", "--run", "r9"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	if rep["outcome"] != "pr" || rep["run_id"] != "r9" || rep["session_id"] != "s-1" || rep["repo"] != "zenie" || rep["summary"].(map[string]any)["fix"] != "f" {
		t.Fatalf("report = %s", b)
	}
}

func TestAgentReportNeedsOutDir(t *testing.T) {
	t.Setenv("ZNF_OUT", "")
	cmd := newAgentCmd()
	cmd.SetIn(strings.NewReader("{}"))
	_, _, err := execCmd(cmd, "report", "--run", "r1")
	if err == nil || exitcode.Code(err) == exitcode.BadArgs {
		t.Fatalf("err = %v (a Stop hook must never exit 2)", err)
	}
}

func TestAgentReportRecordsTranscriptSize(t *testing.T) {
	out := t.TempDir()
	t.Setenv("ZENIFY_HOME", t.TempDir())
	t.Setenv("ZNF_OUT", out)
	savedPR, savedHead := reportPR, reportHead
	reportPR = func(string) (agentseat.PRInfo, bool, error) { return agentseat.PRInfo{}, false, nil }
	reportHead = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { reportPR, reportHead = savedPR, savedHead })
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(tr, []byte("{}\n{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newAgentCmd()
	cmd.SetIn(strings.NewReader(`{"session_id":"s","transcript_path":"` + tr + `","cwd":"/wt"}`))
	if _, _, err := execCmd(cmd, "report", "--run", "r9"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "transcript-from")); strings.TrimSpace(string(b)) != "6" {
		t.Fatalf("transcript-from = %q", b)
	}
}

// agentServeFixture makes a workspace whose overlay maps contact-center-be to contactcenter-be, and a manifest with a broker.
func agentServeFixture(t *testing.T) (ws, manifest string) {
	t.Helper()
	ws = t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".zenify"), 0o750); err != nil {
		t.Fatal(err)
	}
	for f, c := range map[string]string{
		filepath.Join(ws, ".zenify", "manifest.json"): "{}",
		filepath.Join(ws, ".zenify-overlay.yaml"):     "repos:\n  - {name: contact-center-be, path: contactcenter-be}\n",
	} {
		if err := os.WriteFile(f, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifest = filepath.Join(t.TempDir(), "repos.yaml")
	y := "org: o\nrepos:\n  - {name: contact-center-be, url: u, path: repos/contact-center-be}\n  - {name: web, url: u2, path: repos/web}\nbroker:\n  url: https://broker.example\n"
	if err := os.WriteFile(manifest, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	return ws, manifest
}

func TestAgentServeWiresWorkspaceOverlayAndRunner(t *testing.T) {
	home := agentHomeFor(t)
	ws, mp := agentServeFixture(t)
	var got agentseat.Config
	saved, savedExe := runServe, agentExe
	runServe = func(_ context.Context, cfg agentseat.Config) error { got = cfg; return nil }
	agentExe = func() (string, error) { return "/opt/zenify", nil }
	t.Cleanup(func() { runServe, agentExe = saved, savedExe })
	tuneBrokerClient = func(*brokerclient.Client) {}
	t.Cleanup(func() { tuneBrokerClient = nil })
	if _, _, err := execCmd(newAgentCmd(), "serve", "--workspace", ws, "--manifest", mp); err != nil {
		t.Fatal(err)
	}
	if got.Home != home || got.Workspace != canonicalPath(ws) || got.Exe != "/opt/zenify" || got.Caller == nil || got.Runner == nil {
		t.Fatalf("cfg = %+v", got)
	}
	// The overlay (default <workspace>/.zenify-overlay.yaml) decides where a repo lives.
	if p, err := got.RepoPath("contact-center-be"); err != nil || p != filepath.Join(canonicalPath(ws), "contactcenter-be") {
		t.Fatalf("overlay path = %q %v", p, err)
	}
	if p, _ := got.RepoPath("web"); p != filepath.Join(canonicalPath(ws), "repos", "web") {
		t.Fatalf("manifest path = %q", p)
	}
	if _, err := got.RepoPath("nope"); err == nil {
		t.Fatal("an unknown repo must be an error")
	}
}

func TestAgentGuardExitsTwoOutsideTheWorktree(t *testing.T) {
	home := agentHomeFor(t)
	wt := t.TempDir()
	if err := agentseat.SaveRun(home, agentseat.RunInfo{RunID: "r1", Allowed: []string{wt}}); err != nil {
		t.Fatal(err)
	}
	in := func(path string) *strings.Reader {
		return strings.NewReader(`{"tool_name":"Write","cwd":"` + wt + `","tool_input":{"file_path":"` + path + `"}}`)
	}
	ok := newAgentCmd()
	ok.SetIn(in(filepath.Join(wt, "a.txt")))
	if _, _, err := execCmd(ok, "guard", "--run", "r1"); err != nil {
		t.Fatalf("write inside the worktree blocked: %v", err)
	}
	bad := newAgentCmd()
	bad.SetIn(in("/etc/passwd"))
	_, _, err := execCmd(bad, "guard", "--run", "r1")
	if err == nil || exitcode.Code(err) != 2 || !strings.Contains(err.Error(), "/etc/passwd") {
		t.Fatalf("err = %v code=%d", err, exitcode.Code(err))
	}
	unknown := newAgentCmd()
	unknown.SetIn(in(filepath.Join(wt, "a.txt")))
	if _, _, err := execCmd(unknown, "guard", "--run", "nope"); exitcode.Code(err) != 2 {
		t.Fatalf("an unknown run must block: %v", err)
	}
	traversal := newAgentCmd()
	traversal.SetIn(in(filepath.Join(wt, "a.txt")))
	if _, _, err := execCmd(traversal, "guard", "--run", "../x"); exitcode.Code(err) != 2 {
		t.Fatalf("a run id with a slash must block: %v", err)
	}
}

func TestAgentInstallAndStopRunServiceCommands(t *testing.T) {
	home := agentHomeFor(t)
	var ran [][]string
	savedExec, savedOS, savedExe, savedUID := agentExec, agentGOOS, agentExe, agentUID
	agentExec = func(argv []string, _ io.Writer) error { ran = append(ran, argv); return nil }
	agentGOOS, agentUID = "linux", func() int { return 501 }
	agentExe = func() (string, error) { return "/opt/zenify", nil }
	t.Cleanup(func() { agentExec, agentGOOS, agentExe, agentUID = savedExec, savedOS, savedExe, savedUID })
	if _, _, err := execCmd(newAgentCmd(), "install"); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(home, ".config", "systemd", "user", "zenify-agent.service")
	b, err := os.ReadFile(unit)
	if err != nil || !strings.Contains(string(b), "ExecStart=/opt/zenify agent serve") {
		t.Fatalf("unit = %q %v", b, err)
	}
	if len(ran) != 2 || strings.Join(ran[1], " ") != "systemctl --user enable --now zenify-agent" {
		t.Fatalf("install ran %v", ran)
	}
	ran = nil
	if _, _, err := execCmd(newAgentCmd(), "stop"); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || strings.Join(ran[0], " ") != "systemctl --user disable --now zenify-agent" {
		t.Fatalf("stop ran %v", ran)
	}
	if _, err := os.Stat(unit); err == nil {
		t.Fatal("stop left the unit file")
	}
	agentGOOS = "windows"
	if _, _, err := execCmd(newAgentCmd(), "install"); err == nil {
		t.Fatal("an unsupported OS must be refused")
	}
}

func TestAgentGuardBashBlocksPushToMain(t *testing.T) {
	home := agentHomeFor(t)
	wt := t.TempDir()
	if err := agentseat.SaveRun(home, agentseat.RunInfo{RunID: "r1", Worktree: wt, MainCheckout: "/nowhere/main", Allowed: []string{wt}}); err != nil {
		t.Fatal(err)
	}
	run := func(command string) error {
		c := newAgentCmd()
		b, _ := json.Marshal(map[string]any{"tool_name": "Bash", "cwd": wt, "tool_input": map[string]any{"command": command}})
		c.SetIn(strings.NewReader(string(b)))
		_, _, err := execCmd(c, "guard", "--run", "r1")
		return err
	}
	if err := run("git push origin HEAD"); err != nil {
		t.Fatalf("push of the job branch blocked: %v", err)
	}
	if err := run("git push origin HEAD:main"); exitcode.Code(err) != 2 {
		t.Fatalf("push to main must exit 2: %v", err)
	}
}

func TestAgentInstallOnDarwinBootsOutFirstIgnoringNotLoaded(t *testing.T) {
	home := agentHomeFor(t)
	var ran [][]string
	savedExec, savedOS, savedExe, savedUID := agentExec, agentGOOS, agentExe, agentUID
	agentExec = func(argv []string, _ io.Writer) error {
		ran = append(ran, argv)
		if argv[1] == "bootout" {
			return errors.New("Boot-out failed: 5: Input/output error (not loaded)")
		}
		return nil
	}
	agentGOOS, agentUID = "darwin", func() int { return 501 }
	agentExe = func() (string, error) { return "/opt/zenify", nil }
	t.Cleanup(func() { agentExec, agentGOOS, agentExe, agentUID = savedExec, savedOS, savedExe, savedUID })
	if _, _, err := execCmd(newAgentCmd(), "install"); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", "vn.zenify.agent.plist")
	if len(ran) != 2 || ran[0][1] != "bootout" || ran[1][1] != "bootstrap" || ran[1][3] != plist {
		t.Fatalf("install ran %v", ran)
	}
	// stop: bootout fails again, the plist goes anyway.
	ran = nil
	if _, _, err := execCmd(newAgentCmd(), "stop"); err != nil {
		t.Fatalf("stop failed on a bootout error: %v", err)
	}
	if _, err := os.Stat(plist); err == nil {
		t.Fatal("stop left the plist")
	}
}

func TestStatusIsStaleOnlyAfterTheIdleWaitCouldHavePassed(t *testing.T) {
	now := time.Now()
	for age, stale := range map[time.Duration]bool{10 * time.Minute: false, 15 * time.Minute: false, 17 * time.Minute: true} {
		var b strings.Builder
		printAgentState(&b, agentseat.State{Polling: true, UpdatedAt: now.Add(-age)}, now)
		if got := strings.Contains(b.String(), "stale"); got != stale {
			t.Errorf("age %s: stale=%v, output %q", age, got, b.String())
		}
	}
}

func TestAgentReportReadsTheWorktreeOfTheRunNotTheHookCwd(t *testing.T) {
	home := agentHomeFor(t)
	out := t.TempDir()
	t.Setenv("ZNF_OUT", out)
	wt := t.TempDir()
	if err := agentseat.SaveRun(home, agentseat.RunInfo{RunID: "r9", Worktree: wt, Out: out}); err != nil {
		t.Fatal(err)
	}
	savedPR, savedHead := reportPR, reportHead
	var prDir, headDir string
	reportPR = func(dir string) (agentseat.PRInfo, bool, error) { prDir = dir; return agentseat.PRInfo{}, false, nil }
	reportHead = func(dir string) (string, error) { headDir = dir; return "abc123", nil }
	t.Cleanup(func() { reportPR, reportHead = savedPR, savedHead })
	cmd := newAgentCmd()
	cmd.SetIn(strings.NewReader(`{"session_id":"s","cwd":"/workspace-root"}`))
	if _, _, err := execCmd(cmd, "report", "--run", "r9"); err != nil {
		t.Fatal(err)
	}
	if prDir != wt || headDir != wt {
		t.Fatalf("gh ran in %q, git in %q; want the run's worktree %q", prDir, headDir, wt)
	}
	// The head after the turn is where the next turn's no_change judgement starts from.
	if b, _ := os.ReadFile(filepath.Join(out, "head-before.txt")); strings.TrimSpace(string(b)) != "abc123" {
		t.Fatalf("head-before.txt = %q", b)
	}
}
