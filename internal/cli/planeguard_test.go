package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Expected values come from the read-action table and the decision rules in
// the task brief, not from the implementation's own set.
func TestPlaneGuardDecision(t *testing.T) {
	const p = "mcp__zenify-plane__"
	st := map[string]json.RawMessage{"state": json.RawMessage(`"0b1f6f0e-0000-4000-8000-000000000001"`)}
	emptyState := map[string]json.RawMessage{"state": json.RawMessage(`""`)}
	assignees := map[string]json.RawMessage{"assignees": json.RawMessage(`["u1"]`)}
	st["project_id"] = json.RawMessage(`"` + pgProject + `"`)
	zen := func(string) (string, error) { return "ZEN", nil }
	cases := []struct {
		name         string
		tool, action string
		has          bool
		input        map[string]json.RawMessage
		readOnly     bool
		want         string
	}{
		{"list", p + "workitem", "list", true, nil, false, "allow"},
		{"retrieve_by_identifier", p + "workitem", "retrieve_by_identifier", true, nil, false, "allow"},
		{"create", p + "workitem", "create", true, nil, false, "ask"},
		{"manage_assignee", p + "workitem", "manage_assignee", true, nil, false, "ask"},
		{"comment create", p + "workitem_comment", "create", true, nil, false, "ask"},
		{"type resolve", p + "workitem_type", "resolve", true, nil, false, "ask"},
		{"no action", p + "workitem", "", false, nil, false, "ask"},
		{"pql ref", p + "get_pql_reference", "", false, nil, false, "allow"},
		{"upload", p + "workitem_attachment", "upload_from_url", true, nil, false, "ask"},
		{"update state", p + "workitem", "update", true, st, false, "deny"},
		{"create state", p + "workitem", "create", true, st, false, "deny"},
		{"update assignees", p + "workitem", "update", true, assignees, false, "ask"},
		{"update empty state", p + "workitem", "update", true, emptyState, false, "ask"},
		{"other tool state", p + "workitem_comment", "update", true, st, false, "ask"},
		{"ro update", p + "workitem", "update", true, nil, true, "deny"},
		{"ro comment create", p + "workitem_comment", "create", true, nil, true, "deny"},
		{"ro retrieve", p + "workitem", "retrieve", true, nil, true, "allow"},
		{"ro type resolve", p + "workitem_type", "resolve", true, nil, true, "deny"},
		{"ro type list", p + "workitem_type", "list", true, nil, true, "allow"},
		{"ro pql ref", p + "get_pql_reference", "", false, nil, true, "allow"},
		{"ro other no action", p + "workitem", "", false, nil, true, "deny"},
	}
	for _, c := range cases {
		if got, _ := planeGuardDecision(c.tool, c.action, c.has, c.input, c.readOnly, zen); got != c.want {
			t.Errorf("%s: planeGuardDecision(%q, %q, %v, ro=%v) = %q, want %q", c.name, c.tool, c.action, c.has, c.readOnly, got, c.want)
		}
	}
}

func planeGuardRunOut(t *testing.T, in string) planeGuardOut {
	t.Helper()
	var out bytes.Buffer
	if code := runPlaneGuard(strings.NewReader(in), &out); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	var got planeGuardOut
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout not JSON: %q (%v)", out.String(), err)
	}
	return got
}

func TestRunPlaneGuard_ReadMode(t *testing.T) {
	t.Setenv("ZENIFY_PLANE_GUARD", "read")
	const tool = `"tool_name":"mcp__zenify-plane__workitem"`
	for _, in := range []string{
		`{` + tool + `,"tool_input":[1]}`,
		`{` + tool + `,"tool_input":"x"}`,
		`{` + tool + `,"tool_input":{"action":1}}`,
		`{` + tool + `,"tool_input":{"action":null}}`,
		`{` + tool + `,"tool_input":{"action":"create"}}`,
		`{` + tool + `}`,
	} {
		h := planeGuardRunOut(t, in).HookSpecificOutput
		if h.PermissionDecision != "deny" {
			t.Errorf("%s: want deny, got %+v", in, h)
		}
		if !strings.Contains(h.PermissionDecisionReason, "zenify await handoff") || !strings.Contains(h.PermissionDecisionReason, "needs-human") {
			t.Errorf("%s: reason lacks handoff hint: %q", in, h.PermissionDecisionReason)
		}
	}
	if h := planeGuardRunOut(t, `{`+tool+`,"tool_input":{"action":"list"}}`).HookSpecificOutput; h.PermissionDecision != "allow" {
		t.Errorf("list: %+v", h)
	}
	// Unreadable payload: read mode denies instead of staying silent.
	for _, in := range []string{`garbage`, `{"tool_name":1}`} {
		if h := planeGuardRunOut(t, in).HookSpecificOutput; h.PermissionDecision != "deny" {
			t.Errorf("%s: want deny, got %+v", in, h)
		}
	}
	// A non-Plane tool still prints nothing.
	var out bytes.Buffer
	runPlaneGuard(strings.NewReader(`{"tool_name":"Bash","tool_input":{}}`), &out)
	if out.Len() != 0 {
		t.Errorf("Bash: stdout must be empty, got %q", out.String())
	}
}

// The env value is matched case-insensitively and trimmed, so a near-miss
// spelling never silently re-opens writes.
func TestRunPlaneGuard_ReadModeSpellings(t *testing.T) {
	in := `{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"create"}}`
	for env, want := range map[string]string{"Read": "deny", "READ": "deny", " read ": "deny", "": "ask"} {
		t.Setenv("ZENIFY_PLANE_GUARD", env)
		if h := planeGuardRunOut(t, in).HookSpecificOutput; h.PermissionDecision != want {
			t.Errorf("env %q: want %s, got %+v", env, want, h)
		}
	}
}

func TestRunPlaneGuard_DenyStateWrite(t *testing.T) {
	t.Setenv("ZENIFY_PLANE_GUARD", "")
	stubPlaneProject(t, "ZEN", nil)
	for _, st := range []string{`123`, `{"id":"x"}`, `["x"]`} {
		in := `{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"update","project_id":"` + pgProject + `","state":` + st + `}}`
		if h := planeGuardRunOut(t, in).HookSpecificOutput; h.PermissionDecision != "deny" || h.PermissionDecisionReason != planeStateReason {
			t.Errorf("state %s: want deny, got %+v", st, h)
		}
	}
	for _, st := range []string{`null`, `""`} {
		in := `{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"update","state":` + st + `}}`
		if h := planeGuardRunOut(t, in).HookSpecificOutput; h.PermissionDecision != "ask" {
			t.Errorf("state %s: want ask, got %+v", st, h)
		}
	}
	h := planeGuardRunOut(t, `{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"update","project_id":"`+pgProject+`","state":"abc"}}`).HookSpecificOutput
	if h.PermissionDecision != "deny" || !strings.Contains(h.PermissionDecisionReason, "state do Zenie chuyển") || //znf:allow-lang
		!strings.Contains(h.PermissionDecisionReason, "mcp__zenify-zenie__item_move") {
		t.Fatalf("got %+v", h)
	}
}

type planeGuardOut struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

func TestRunPlaneGuard_Output(t *testing.T) {
	t.Setenv("ZENIFY_PLANE_GUARD", "")
	var out bytes.Buffer
	code := runPlaneGuard(strings.NewReader(`{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"create"}}`), &out)
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	var got planeGuardOut
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout not JSON: %q (%v)", out.String(), err)
	}
	h := got.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "ask" {
		t.Fatalf("got %+v", h)
	}
	if h.PermissionDecisionReason != "Plane: mcp__zenify-plane__workitem create ghi bằng tài khoản của bạn" { //znf:allow-lang
		t.Fatalf("reason = %q", h.PermissionDecisionReason)
	}

	out.Reset()
	if code := runPlaneGuard(strings.NewReader(`{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"list"}}`), &out); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	got = planeGuardOut{}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout not JSON: %q", out.String())
	}
	if got.HookSpecificOutput.PermissionDecision != "allow" || got.HookSpecificOutput.PermissionDecisionReason != "Plane: chỉ đọc" { //znf:allow-lang
		t.Fatalf("list: %+v", got.HookSpecificOutput)
	}

	for _, in := range []string{`{"tool_name":"Bash","tool_input":{"command":"ls"}}`, `not json`, ``} {
		out.Reset()
		if code := runPlaneGuard(strings.NewReader(in), &out); code != 0 {
			t.Fatalf("%q: exit = %d", in, code)
		}
		if out.Len() != 0 {
			t.Fatalf("%q: stdout must be empty, got %q", in, out.String())
		}
	}
}

// A Plane tool whose tool_input cannot be decoded (or whose action is not a
// readable string) must ask; input whose tool_name cannot be read stays silent.
func TestRunPlaneGuard_UndecodableInput(t *testing.T) {
	t.Setenv("ZENIFY_PLANE_GUARD", "")
	const tool = `"tool_name":"mcp__zenify-plane__workitem"`
	for in, want := range map[string]string{
		`{` + tool + `,"tool_input":[1]}`:                      "ask",
		`{` + tool + `,"tool_input":"x"}`:                      "ask",
		`{` + tool + `,"tool_input":{"action":1}}`:             "ask",
		`{` + tool + `,"tool_input":{"action":null}}`:          "ask",
		`{"tool_name":"mcp__zenify-plane__get_pql_reference"}`: "allow",
		`{"tool_name":"Bash","tool_input":[1]}`:                "",
		`{"tool_name":1,"tool_input":{}}`:                      "",
		`garbage`:                                              "",
	} {
		var out bytes.Buffer
		if code := runPlaneGuard(strings.NewReader(in), &out); code != 0 {
			t.Fatalf("%s: exit = %d", in, code)
		}
		if want == "" {
			if out.Len() != 0 {
				t.Errorf("%s: stdout must be empty, got %q", in, out.String())
			}
			continue
		}
		var got planeGuardOut
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.HookSpecificOutput.PermissionDecision != want {
			t.Errorf("%s: want %s, got %q", in, want, out.String())
		}
	}
}

func TestDispatchHook_PlaneGuardOutsideWorkspace(t *testing.T) {
	old := planeGuardRun
	planeGuardRun = func(w io.Writer) int {
		return runPlaneGuard(strings.NewReader(`{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"create"}}`), w)
	}
	t.Cleanup(func() { planeGuardRun = old })
	var buf bytes.Buffer
	if code := dispatchHook("plane-guard", "", &buf); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(buf.String(), `"ask"`) || strings.TrimSpace(buf.String()) == "{}" {
		t.Fatalf("plane-guard must run outside a workspace: %q", buf.String())
	}
}

const pgProject = "11111111-1111-4111-8111-111111111111"

// stubPlaneProject replaces the project lookup for one test and returns the ids it was asked for.
func stubPlaneProject(t *testing.T, identifier string, err error) *[]string {
	t.Helper()
	var asked []string
	old := planeProjectIdentifier
	planeProjectIdentifier = func(id string) (string, error) {
		asked = append(asked, id)
		return identifier, err
	}
	t.Cleanup(func() { planeProjectIdentifier = old })
	return &asked
}

func pgStateInput(action, projectID, state string) string {
	in := `{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"` + action + `"`
	if projectID != "" {
		in += `,"project_id":` + projectID
	}
	return in + `,"state":` + state + `}}`
}

// State is denied only for the projects Zenie moves; an unknown project fails closed.
func TestRunPlaneGuard_StateByProject(t *testing.T) {
	cases := []struct {
		name, identifier string
		err              error
		decision, write  string
		reason           string // of the deny
	}{
		{"zen", "ZEN", nil, "deny", "deny", planeStateReason},
		{"ops", "OPS", nil, "deny", "deny", planeStateReason},
		{"lowercase", "zen", nil, "deny", "deny", planeStateReason},
		{"other project", "AI", nil, "ask", "allow", ""},
		{"lookup error", "", errors.New("boom"), "deny", "deny", planeProjectUnknownReason},
		{"error with identifier", "AI", errors.New("boom"), "deny", "deny", planeProjectUnknownReason},
		{"empty identifier", "", nil, "deny", "deny", planeProjectUnknownReason},
	}
	for _, c := range cases {
		for env, want := range map[string]string{"": c.decision, "write": c.write, " WRITE ": c.write} {
			for _, action := range []string{"create", "update"} {
				t.Setenv("ZENIFY_PLANE_GUARD", env)
				asked := stubPlaneProject(t, c.identifier, c.err)
				h := planeGuardRunOut(t, pgStateInput(action, `"`+pgProject+`"`, `"s1"`)).HookSpecificOutput
				if h.PermissionDecision != want || (want == "deny" && h.PermissionDecisionReason != c.reason) {
					t.Errorf("%s %s env %q: got %+v", c.name, action, env, h)
				}
				if len(*asked) != 1 || (*asked)[0] != pgProject {
					t.Errorf("%s: lookups = %q", c.name, *asked)
				}
			}
		}
	}
}

// Without a usable project_id the state write is denied and nothing is looked up.
func TestRunPlaneGuard_StateBadProjectID(t *testing.T) {
	for _, id := range []string{"", `""`, `null`, `123`, `["` + pgProject + `"]`, `"AI"`, `"../users/me"`, `"` + pgProject + `/x"`} {
		for _, env := range []string{"", "write"} {
			t.Setenv("ZENIFY_PLANE_GUARD", env)
			asked := stubPlaneProject(t, "AI", nil)
			h := planeGuardRunOut(t, pgStateInput("update", id, `"s1"`)).HookSpecificOutput
			if h.PermissionDecision != "deny" || h.PermissionDecisionReason != planeProjectUnknownReason {
				t.Errorf("project_id %s env %q: got %+v", id, env, h)
			}
			if len(*asked) != 0 {
				t.Errorf("project_id %s: looked up %q", id, *asked)
			}
		}
	}
}

// No lookup when there is no state to set, or in read mode.
func TestRunPlaneGuard_StateNoLookup(t *testing.T) {
	asked := stubPlaneProject(t, "ZEN", nil)
	t.Setenv("ZENIFY_PLANE_GUARD", "")
	for _, st := range []string{`null`, `""`} {
		if h := planeGuardRunOut(t, pgStateInput("update", `"`+pgProject+`"`, st)).HookSpecificOutput; h.PermissionDecision != "ask" {
			t.Errorf("state %s: got %+v", st, h)
		}
	}
	t.Setenv("ZENIFY_PLANE_GUARD", "read")
	h := planeGuardRunOut(t, pgStateInput("update", `"`+pgProject+`"`, `"s1"`)).HookSpecificOutput
	if h.PermissionDecision != "deny" || h.PermissionDecisionReason != planeReadOnlyReason {
		t.Errorf("read mode: got %+v", h)
	}
	if len(*asked) != 0 {
		t.Errorf("lookups = %q", *asked)
	}
}

// pgWorkspace points the hook's cwd at a workspace with a PAT and the manifest's Plane at handler.
func pgWorkspace(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	savedManifest, savedClient := trustedBrokerManifest, trackPlaneClient
	yaml := "org: o\nrepos:\n  - name: r\n    url: u\nplane:\n  url: " + srv.URL + "\n  workspace: zenify\n"
	trustedBrokerManifest = func() ([]byte, string) { return []byte(yaml), "test-plane" }
	trackPlaneClient = srv.Client()
	t.Cleanup(func() { trustedBrokerManifest, trackPlaneClient = savedManifest, savedClient })
	ws := planeTrackWS(t, "test-pat")
	if err := os.WriteFile(filepath.Join(ws, ".zenify", "manifest.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
}

func TestPlaneProjectIdentifierLookup(t *testing.T) {
	for _, c := range []struct {
		name     string
		status   int
		body     string
		decision string
		reason   string
	}{
		{"zenie project", 200, `{"identifier":"ZEN"}`, "deny", planeStateReason},
		{"other project", 200, `{"identifier":"AI"}`, "ask", ""},
		{"404", 404, `{"identifier":"AI"}`, "deny", planeProjectUnknownReason},
		{"500", 500, `{"identifier":"AI"}`, "deny", planeProjectUnknownReason},
		{"empty identifier", 200, `{"identifier":""}`, "deny", planeProjectUnknownReason},
		{"not json", 200, `<html>`, "deny", planeProjectUnknownReason},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ZENIFY_PLANE_GUARD", "")
			var mu sync.Mutex
			var requests []string
			pgWorkspace(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-API-Key"))
				mu.Unlock()
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			h := planeGuardRunOut(t, pgStateInput("update", `"`+pgProject+`"`, `"s1"`)).HookSpecificOutput
			if h.PermissionDecision != c.decision || (c.reason != "" && h.PermissionDecisionReason != c.reason) {
				t.Errorf("got %+v", h)
			}
			want := "GET /api/v1/workspaces/zenify/projects/" + pgProject + "/ test-pat"
			mu.Lock()
			defer mu.Unlock()
			if len(requests) != 1 || requests[0] != want {
				t.Errorf("requests = %q, want %q", requests, want)
			}
		})
	}
}

// A Plane that does not answer must not hold the tool call past the lookup timeout.
func TestPlaneProjectIdentifierLookup_Timeout(t *testing.T) {
	t.Setenv("ZENIFY_PLANE_GUARD", "write")
	release := make(chan struct{})
	pgWorkspace(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) }) // runs before the server's Close, which waits for the handler
	old := planeLookupTimeout
	planeLookupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { planeLookupTimeout = old })
	start := time.Now()
	h := planeGuardRunOut(t, pgStateInput("update", `"`+pgProject+`"`, `"s1"`)).HookSpecificOutput
	if h.PermissionDecision != "deny" || h.PermissionDecisionReason != planeProjectUnknownReason {
		t.Errorf("got %+v", h)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %s", d)
	}
}

// Write mode lets a user who opted in through their own env skip the prompt on
// Plane writes; setting state on a Zenie project stays denied and unreadable input still asks.
func TestRunPlaneGuard_WriteMode(t *testing.T) {
	stubPlaneProject(t, "OPS", nil)
	for _, env := range []string{"write", " WRITE "} {
		t.Setenv("ZENIFY_PLANE_GUARD", env)
		cases := []struct{ in, want string }{
			{`{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"create","name":"x"}}`, "allow"},
			{`{"tool_name":"mcp__zenify-plane__workitem_link","tool_input":{"action":"create"}}`, "allow"},
			{`{"tool_name":"mcp__zenify-plane__workitem","tool_input":{"action":"update","project_id":"` + pgProject + `","state":"s1"}}`, "deny"},
			{`{"tool_name":"mcp__zenify-plane__workitem","tool_input":"bad"}`, "ask"},
		}
		for _, c := range cases {
			var out bytes.Buffer
			if code := runPlaneGuard(strings.NewReader(c.in), &out); code != 0 {
				t.Fatalf("%s %q: exit = %d", env, c.in, code)
			}
			var got planeGuardOut
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("%s %q: stdout not JSON: %q", env, c.in, out.String())
			}
			if got.HookSpecificOutput.PermissionDecision != c.want {
				t.Fatalf("%s %q: decision = %+v, want %s", env, c.in, got.HookSpecificOutput, c.want)
			}
		}
	}
}
