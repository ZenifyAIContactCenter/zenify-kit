package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPlaneSlugRe(t *testing.T) {
	re := planeSlugRe("AI")
	for slug, want := range map[string]string{
		"zen-12-x": "zen", "ops-38-alerts": "ops", "ai-57-lumi-fix": "ai", "ai-9": "ai",
	} {
		if m := re.FindStringSubmatch(slug); m == nil || m[1] != want {
			t.Errorf("%q: match = %v, want key %s", slug, m, want)
		}
	}
	for _, slug := range []string{"zenify-12", "zen-fix", "ai-fix-1", "mail-12-x", "opsx-1", "kb-3-x"} {
		if re.MatchString(slug) {
			t.Errorf("%q must not match", slug)
		}
	}
	// Without a declared key, AI is not accepted (Zenify repos unchanged).
	if planeSlugRe().MatchString("ai-57-x") {
		t.Error("ai-57 must not match without a declared AI project")
	}
	if !planeSlugRe().MatchString("zen-1-x") || !planeSlugRe("ZEN").MatchString("zen-1-x") {
		t.Error("zen must keep matching")
	}
}

func TestPlaneKeys(t *testing.T) {
	repo := t.TempDir()
	write := func(body string) {
		if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, ".claude", "worktree.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{}`)
	if got := strings.Join(planeKeysFor(repo), ","); got != "ZEN,OPS" {
		t.Errorf("undeclared keys = %s", got)
	}
	write(`{"plane":{"project":"AI","labels":{"product":"lumi"}}}`)
	if got := strings.Join(planeKeysFor(repo), ","); got != "ZEN,OPS,AI" {
		t.Errorf("declared keys = %s", got)
	}
	write(`{"plane":{"project":"zen"}}`)
	if got := strings.Join(planeKeysFor(repo), ","); got != "ZEN,OPS" {
		t.Errorf("zen declared keys = %s", got)
	}
}

// fakePlaneLabels serves projects ZEN and AI, a label list and label/work-item creation.
type fakePlaneLabels struct {
	mu               sync.Mutex
	labels           []map[string]any
	posted           []map[string]any
	items            []map[string]any
	failLabels       bool
	rejectItemLabels bool
	withParents      bool
	itemMode         string // "garbage" = 201 with an undecodable body, "500" = write then 5xx, "400plain" = 400 not naming labels
	itemPosts        int
}

func newFakePlaneLabels(t *testing.T, f *fakePlaneLabels) {
	t.Helper()
	const base = "/api/v1/workspaces/zenify/projects/"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/api/v1/users/me/":
			_, _ = io.WriteString(w, `{"id":"u-dev"}`)
		case r.Method == http.MethodGet && r.URL.Path == base:
			_, _ = io.WriteString(w, `{"results":[{"id":"p-zen","identifier":"ZEN"},{"id":"p-ai","identifier":"AI"}],"next_page_results":false}`)
		case r.URL.Path == base+"p-ai/labels/" && f.failLabels:
			http.Error(w, "forbidden", http.StatusForbidden)
		case r.Method == http.MethodGet && r.URL.Path == base+"p-ai/labels/":
			b, _ := json.Marshal(map[string]any{"results": f.labels, "next_page_results": false})
			_, _ = w.Write(b)
		case r.Method == http.MethodPost && r.URL.Path == base+"p-ai/labels/":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.posted = append(f.posted, body)
			l := map[string]any{"id": "lb-" + body["name"].(string), "name": body["name"]}
			if f.withParents {
				l["parent"] = body["parent"]
			}
			f.labels = append(f.labels, l)
			w.WriteHeader(http.StatusCreated)
			b, _ := json.Marshal(l)
			_, _ = w.Write(b)
		case r.Method == http.MethodPost && r.URL.Path == base+"p-ai/work-items/":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.itemPosts++
			switch f.itemMode {
			case "garbage":
				f.items = append(f.items, body)
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, "not json")
				return
			case "500":
				f.items = append(f.items, body)
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			case "400plain":
				http.Error(w, "name is required", http.StatusBadRequest)
				return
			}
			if f.rejectItemLabels && body["labels"] != nil {
				http.Error(w, "bad labels", http.StatusBadRequest)
				return
			}
			f.items = append(f.items, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"wi-1","sequence_id":57}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	saved, savedClient := trustedBrokerManifest, trackPlaneClient
	yaml := "org: o\nrepos:\n  - name: r\n    url: u\nplane:\n  url: " + srv.URL + "\n  workspace: zenify\n"
	trustedBrokerManifest = func() ([]byte, string) { return []byte(yaml), "test-plane" }
	trackPlaneClient = srv.Client()
	t.Cleanup(func() { trustedBrokerManifest, trackPlaneClient = saved, savedClient })
}

func declaredRepo(t *testing.T, body string) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".claude", "worktree.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo
}

const aiRepo = `{"plane":{"project":"AI","labels":{"product":"lumi"}}}`

func TestPlaneAuto_CreatesParentChildLabels(t *testing.T) {
	f := &fakePlaneLabels{withParents: true}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	out, err := runPlane(ws, "auto", "Fix replay", "--description", "why", "--repo", declaredRepo(t, aiRepo), "--label", "core/knowledge")
	if err != nil {
		t.Fatalf("auto: %v (%s)", err, out)
	}
	if strings.TrimSpace(out) != "AI-57" {
		t.Errorf("stdout = %q, want AI-57", out)
	}
	// product (top), lumi (child of product), core (top), knowledge (child of core)
	if len(f.posted) != 4 {
		t.Fatalf("label posts = %v, want 4", f.posted)
	}
	if f.posted[0]["name"] != "product" || f.posted[0]["parent"] != nil {
		t.Errorf("first post = %v, want top-level product", f.posted[0])
	}
	if f.posted[1]["name"] != "lumi" || f.posted[1]["parent"] != "lb-product" {
		t.Errorf("second post = %v, want lumi under lb-product", f.posted[1])
	}
	ids, _ := f.items[0]["labels"].([]any)
	if len(ids) != 2 || ids[0] != "lb-lumi" || ids[1] != "lb-knowledge" {
		t.Errorf("item labels = %v", f.items[0]["labels"])
	}
}

func TestPlaneAuto_ReusesExistingLabels(t *testing.T) {
	f := &fakePlaneLabels{withParents: true, labels: []map[string]any{
		{"id": "l-p", "name": "product", "parent": nil},
		{"id": "l-lumi", "name": "lumi", "parent": "l-p"},
		{"id": "l-other", "name": "lumi", "parent": "l-x"},
	}}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	if out, err := runPlane(ws, "auto", "T", "--repo", declaredRepo(t, aiRepo)); err != nil || strings.TrimSpace(out) != "AI-57" {
		t.Fatalf("auto: %v %q", err, out)
	}
	if len(f.posted) != 0 {
		t.Errorf("created labels %v, want none", f.posted)
	}
	if ids, _ := f.items[0]["labels"].([]any); len(ids) != 1 || ids[0] != "l-lumi" {
		t.Errorf("item labels = %v, want [l-lumi]", f.items[0]["labels"])
	}
}

func TestPlaneAuto_ListWithoutParentField_NoDuplicate(t *testing.T) {
	f := &fakePlaneLabels{labels: []map[string]any{{"id": "l-p", "name": "product"}, {"id": "l-lumi", "name": "lumi"}}}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	if _, err := runPlane(ws, "auto", "T", "--repo", declaredRepo(t, aiRepo)); err != nil {
		t.Fatal(err)
	}
	if len(f.posted) != 0 {
		t.Errorf("created %v although the labels exist", f.posted)
	}
}

func TestPlaneAuto_LabelFailureStillCreatesItem(t *testing.T) {
	f := &fakePlaneLabels{failLabels: true}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	out, err := runPlane(ws, "auto", "T", "--repo", declaredRepo(t, aiRepo))
	if err != nil {
		t.Fatalf("auto: %v", err)
	}
	if !strings.Contains(out, "AI-57") || !strings.Contains(out, "warning") {
		t.Errorf("out = %q, want the key and a warning", out)
	}
	if _, has := f.items[0]["labels"]; has {
		t.Errorf("item carries labels %v", f.items[0]["labels"])
	}
}

func TestPlaneAuto_FailsOpen(t *testing.T) {
	// No declaration: silent no-op.
	f := &fakePlaneLabels{}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	if out, err := runPlane(ws, "auto", "T", "--repo", declaredRepo(t, `{}`)); err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("undeclared: err=%v out=%q", err, out)
	}
	if len(f.items) != 0 {
		t.Error("created an item without a declaration")
	}
	// No PAT: exit 0, one skip line, no key.
	wsNoPAT := planeTrackWS(t, "")
	out, err := runPlane(wsNoPAT, "auto", "T", "--repo", declaredRepo(t, aiRepo))
	if err != nil || !strings.Contains(out, "auto-create skipped") || strings.Contains(out, "AI-") {
		t.Errorf("no PAT: err=%v out=%q", err, out)
	}
	// Empty title and a bad stanza: still exit 0.
	if out, err := runPlane(ws, "auto", " ", "--repo", declaredRepo(t, aiRepo)); err != nil || !strings.Contains(out, "auto-create skipped") {
		t.Errorf("empty title: err=%v out=%q", err, out)
	}
	if out, err := runPlane(ws, "auto", "T", "--repo", declaredRepo(t, `{"plane":{"project":"A I"}}`)); err != nil || !strings.Contains(out, "auto-create skipped") {
		t.Errorf("bad stanza: err=%v out=%q", err, out)
	}
	// Unknown project in Plane: still exit 0.
	out, err = runPlane(ws, "auto", "T", "--repo", declaredRepo(t, `{"plane":{"project":"NOPE"}}`))
	if err != nil || !strings.Contains(out, "auto-create skipped") {
		t.Errorf("bad project: err=%v out=%q", err, out)
	}
}

func TestPlaneCreate_DeclaredDefaultsAndJSON(t *testing.T) {
	f := &fakePlaneLabels{withParents: true}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	out, err := runPlane(ws, "create", "T", "--json", "--repo", declaredRepo(t, aiRepo))
	if err != nil {
		t.Fatalf("create: %v (%s)", err, out)
	}
	var got planeCreated
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	if got.Key != "AI-57" || got.Project != "AI" || len(got.Labels) != 1 || got.Labels[0] != "product/lumi" {
		t.Errorf("got %+v", got)
	}
	// An explicit other project keeps the declared labels off.
	f2 := &fakePlaneLabels{}
	newFakePlaneLabels(t, f2)
	if _, err := runPlane(ws, "create", "T", "--project", "ZEN", "--repo", declaredRepo(t, aiRepo)); err == nil {
		t.Log("ZEN create has no work-items route in this fake; error expected")
	}
	if len(f2.posted) != 0 {
		t.Errorf("declared labels leaked into ZEN: %v", f2.posted)
	}
}

func TestPlaneDeclared(t *testing.T) {
	run := func(args ...string) (string, error) {
		root := NewRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"plane", "declared"}, args...))
		err := root.Execute()
		return out.String(), err
	}
	out, err := run("--repo", declaredRepo(t, aiRepo))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"project":"AI","keys":["ZEN","OPS","AI"],"labels":["product/lumi"]}`
	if strings.TrimSpace(out) != want {
		t.Errorf("declared = %s, want %s", out, want)
	}
	out, _ = run("--repo", declaredRepo(t, `{}`))
	if strings.TrimSpace(out) != `{"project":"","keys":["ZEN","OPS"],"labels":[]}` {
		t.Errorf("undeclared = %s", out)
	}
}

// The key goes to stdout and every warning to stderr, so KEY=$(zenify plane auto ...) is just the key.
func TestPlaneAuto_StdoutIsOnlyTheKey(t *testing.T) {
	f := &fakePlaneLabels{failLabels: true}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	root := NewRootCmd()
	var so, se bytes.Buffer
	root.SetOut(&so)
	root.SetErr(&se)
	root.SetArgs([]string{"plane", "auto", "T", "--repo", declaredRepo(t, aiRepo), "--workspace", ws})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(so.String()) != "AI-57" || !strings.Contains(se.String(), "warning") {
		t.Errorf("stdout=%q stderr=%q", so.String(), se.String())
	}
}

func TestPlaneCreate_ItemRefusesLabels_RetriesWithout(t *testing.T) {
	f := &fakePlaneLabels{withParents: true, rejectItemLabels: true}
	newFakePlaneLabels(t, f)
	ws := planeTrackWS(t, "pat-1")
	out, err := runPlane(ws, "auto", "T", "--repo", declaredRepo(t, aiRepo))
	if err != nil || !strings.Contains(out, "AI-57") {
		t.Fatalf("err=%v out=%q", err, out)
	}
	if len(f.items) != 1 || f.items[0]["labels"] != nil {
		t.Errorf("items = %v, want one without labels", f.items)
	}
}

// An outcome that may have written the item (undecodable 2xx, 5xx) or a 4xx that does not name labels
// must never be re-POSTed: that would create a second item.
func TestPlaneCreate_AmbiguousOrNonLabelFailure_NeverRetries(t *testing.T) {
	for _, mode := range []string{"garbage", "500", "400plain"} {
		f := &fakePlaneLabels{withParents: true, itemMode: mode}
		newFakePlaneLabels(t, f)
		ws := planeTrackWS(t, "pat-1")
		_, err := runPlane(ws, "create", "T", "--repo", declaredRepo(t, aiRepo))
		if err == nil {
			t.Errorf("%s: want an error", mode)
		}
		if f.itemPosts != 1 {
			t.Errorf("%s: item POSTed %d times, want exactly 1", mode, f.itemPosts)
		}
	}
}
