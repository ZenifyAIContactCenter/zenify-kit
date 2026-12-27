package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakePlaneRelate serves KB-1..KB-4 as ids i-1..i-4; KB-1 is already blocked by KB-2 and blocks KB-4.
func fakePlaneRelate(t *testing.T, made string, posts *[]map[string]any) {
	t.Helper()
	const root = "/api/v1/workspaces/zenify/"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, isItem := strings.CutPrefix(r.URL.Path, root+"work-items/KB-")
		n = strings.TrimLeft(strings.TrimSuffix(n, "/"), "0")
		switch {
		case isItem && strings.Contains("1234", n):
			_, _ = io.WriteString(w, `{"id":"i-`+n+`","project":"p-kb"}`)
		case r.URL.Path == root+"projects/p-kb/work-items/i-1/relations/" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"blocked_by":[{"issue_id":"i-2"}],"blocking":[{"issue_id":"i-4"}]}`)
		case r.URL.Path == root+"projects/p-kb/work-items/i-1/relations/" && r.Method == http.MethodPost:
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			*posts = append(*posts, b)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, made)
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

func TestPlaneRelate(t *testing.T) {
	const one = `[{"id":"i-3"}]`
	cases := []struct {
		name, made, out, err string
		args                 []string
		posts                int
	}{
		{"adds only the missing one", one, "blocked by KB-3: added\nplane: KB-1 blocked by KB-2: already set", "", []string{"kb-1", "--blocked-by", "KB-2,KB-3,KB-3"}, 1},
		{"already set", one, "KB-2: already set", "", []string{"KB-1", "--blocked-by", "KB-2"}, 0},
		{"refuses a two-way block", one, "", "KB-4 is already blocked by KB-1", []string{"KB-1", "--blocked-by", "KB-3,KB-4"}, 0},
		{"unknown key writes nothing", one, "", "KB-9", []string{"KB-1", "--blocked-by", "KB-3,KB-9"}, 0},
		{"itself", one, "", "itself", []string{"KB-1", "--blocked-by", "kb-1"}, 0},
		{"itself under another spelling", one, "", "same work item", []string{"KB-1", "--blocked-by", "KB-01"}, 0},
		{"same blocker twice under two spellings", one, "KB-3: added", "", []string{"KB-1", "--blocked-by", "KB-3,KB-03"}, 1},
		{"bad key", one, "", "not a work item key", []string{"KB-1", "--blocked-by", "../x"}, 0},
		{"no flag", one, "", "--blocked-by is required", []string{"KB-1"}, 0},
		{"plane recorded none", `[]`, "", "recorded 0 of 1", []string{"KB-1", "--blocked-by", "KB-3"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var posts []map[string]any
			fakePlaneRelate(t, tc.made, &posts)
			out, err := runPlane(planeTrackWS(t, "pat-1"), append([]string{"relate"}, tc.args...)...)
			if tc.err == "" && err != nil {
				t.Fatalf("err = %v", err)
			}
			if tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("err = %v, want %q", err, tc.err)
			}
			if !strings.Contains(out, tc.out) {
				t.Errorf("out = %q, want %q", out, tc.out)
			}
			if len(posts) != tc.posts {
				t.Fatalf("posts = %v, want %d", posts, tc.posts)
			}
			if tc.posts == 1 {
				ids, _ := posts[0]["issues"].([]any)
				if posts[0]["relation_type"] != "blocked_by" || len(ids) != 1 || ids[0] != "i-3" {
					t.Errorf("body = %v", posts[0])
				}
			}
		})
	}
}
