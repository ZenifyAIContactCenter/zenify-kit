package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// planeHookTimeoutVar bounds the whole hook, all requests together.
var planeHookTimeoutVar = 8 * time.Second

// planeSlugRe picks the project key and work item number out of a `wt new` slug. ZEN and OPS are
// always accepted; extra adds the repo's declared project key (e.g. AI). `zenify-12` never matches:
// the digits must follow the key and a dash directly.
func planeSlugRe(extra ...string) *regexp.Regexp {
	alts := []string{"zen", "ops"}
	for _, k := range extra {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && !slices.Contains(alts, k) {
			alts = append(alts, regexp.QuoteMeta(k))
		}
	}
	return regexp.MustCompile(`^(` + strings.Join(alts, "|") + `)-(\d+)`)
}

// planeStartHook is wt.NewOptions.OnStart: for a zen-<n>, ops-<n> or <declared key>-<n> slug it moves that item
// on Plane to In Progress with the developer's PAT (spec workflow-state-notify
// §2G). The returned string is a warning; "" means done or nothing to do.
func planeStartHook(getenv func(string) string, ws string, client *http.Client, extraKeys ...string) func(slug string) string {
	slugRe := planeSlugRe(extraKeys...)
	return func(slug string) string {
		m := slugRe.FindStringSubmatch(slug)
		if m == nil {
			return ""
		}
		key := strings.ToUpper(m[1]) + "-" + m[2]
		pat, err := planePAT(getenv, ws)
		if err != nil || pat == "" {
			return fmt.Sprintf("plane: no %s, %s not moved to In Progress (run zenify up --apply to add it)", planePATKey, key)
		}
		man, err := brokerManifest("", "")
		if err != nil || man.Plane == nil {
			return fmt.Sprintf("plane: no Plane in the manifest, %s not moved", key)
		}
		ctx, cancel := context.WithTimeout(context.Background(), planeHookTimeoutVar)
		defer cancel()
		p := planeAPI{ctx: ctx, client: client, base: strings.TrimRight(man.Plane.URL, "/") + "/api/v1", pat: pat}
		w, err := startZenItem(p, man.Plane.Workspace, key)
		if err != nil {
			return fmt.Sprintf("plane: %s not moved to In Progress: %v", key, err)
		}
		return w
	}
}

type planeState struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Group  string `json:"group"`
	Triage bool   `json:"is_triage"`
}

// startZenItem applies the §2G rules to one work item. The holder comes from
// the assignees, which also carry watchers. Backlog and Todo are cycle columns
// (outside / inside a cycle) and say nothing about who holds the item, so both
// are judged by the assignees: none = free, only the dev = the dev's.
func startZenItem(p planeAPI, slug, key string) (string, error) {
	var me struct {
		ID string `json:"id"`
	}
	if err := p.do(http.MethodGet, "/users/me/", nil, &me); err != nil {
		return "", err
	}
	if me.ID == "" {
		return fmt.Sprintf("plane: cannot tell who you are, %s not moved", key), nil
	}
	var item struct {
		ID        string   `json:"id"`
		Project   string   `json:"project"`
		State     string   `json:"state"`
		Assignees []string `json:"assignees"`
	}
	if err := p.do(http.MethodGet, "/workspaces/"+slug+"/work-items/"+key+"/", nil, &item); err != nil {
		return "", err
	}
	var states struct {
		Results []planeState `json:"results"`
	}
	proj := "/workspaces/" + slug + "/projects/" + url.PathEscape(item.Project)
	if err := p.do(http.MethodGet, proj+"/states/", nil, &states); err != nil {
		return "", err
	}
	var cur, target *planeState
	for i := range states.Results {
		s := &states.Results[i]
		if s.ID == item.State {
			cur = s
		}
		if s.Name == "In Progress" {
			target = s
		}
	}
	// Plane does not list the triage (Intake) state, so an unlisted state is usually Intake.
	if cur == nil {
		return fmt.Sprintf("plane: %s is in Intake or an unlisted state, not moved", key), nil
	}
	// A triage state is Intake.
	if cur.Triage {
		return fmt.Sprintf("plane: %s is in Intake, not moved", key), nil
	}
	dev := slices.Contains(item.Assignees, me.ID)
	body := map[string]any{}
	switch cur.Group {
	case "started":
		return "", nil
	case "completed", "cancelled":
		return fmt.Sprintf("plane: %s is %s, not moved", key, cur.Name), nil
	case "unstarted", "backlog":
		// No assignee = nobody holds it.
		if len(item.Assignees) == 0 {
			body["assignees"] = []string{me.ID}
		} else if !dev {
			return fmt.Sprintf("plane: %s is held by someone else (%s), not moved", key, cur.Name), nil
		} else if len(item.Assignees) > 1 {
			// Watchers (requester, BA, QC) share the list with the holder, and only zenie knows which one holds it:
			// a listed dev may be a watcher of someone else's item. zenie moves it when it sees the pushed branch.
			return fmt.Sprintf("plane: %s is in %s with other assignees, holder unknown here, not moved (zenie moves it when it sees your branch)", key, cur.Name), nil
		}
	default:
		return fmt.Sprintf("plane: %s has unknown state group %q, not moved", key, cur.Group), nil
	}
	if target == nil {
		return fmt.Sprintf("plane: project has no In Progress state, %s not moved", key), nil
	}
	body["state"] = target.ID
	if err := p.do(http.MethodPatch, proj+"/work-items/"+url.PathEscape(item.ID)+"/", body, nil); err != nil {
		return "", err
	}
	return "", nil
}

type planeAPI struct {
	ctx    context.Context
	client *http.Client
	base   string
	pat    string
}

// planeStatusError is a non-2xx answer from Plane: the status plus a bounded slice of the body, so a
// caller can tell a definitive rejection from an unknown outcome. Error() names the status only.
type planeStatusError struct {
	status int
	body   string
	msg    string
}

func (e *planeStatusError) Error() string { return e.msg }

// do sends one Plane REST call with the PAT in X-API-Key. Errors name the
// status only, never the token.
func (p planeAPI) do(method, path string, in, out any) error {
	var rd io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(p.ctx, method, p.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", p.pat)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach Plane: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		err := &planeStatusError{status: resp.StatusCode, body: string(snippet), msg: fmt.Sprintf("plane answered %s for %s %s", resp.Status, method, path)}
		if resp.StatusCode == http.StatusTooManyRequests {
			return &rateLimitError{err: err, until: rateLimitUntil(resp.Header, time.Now())}
		}
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}
