package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/wt"
)

func newPlaneCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "plane",
		Short: "Làm việc với Plane bằng PAT của chính dev", //znf:allow-lang
	}
	c.AddCommand(newPlaneCreateCmd(), newPlaneDeclaredCmd(), newPlaneAutoCmd(), newPlaneRelateCmd())
	return c
}

// defaultPlaneProject is the project `plane create` uses when neither --project nor a repo declaration names one.
const defaultPlaneProject = "ZEN"

// declaredPlane reads the "plane" stanza of <repo>/.claude/worktree.json. repo "" = the git root of
// cwd. Fails open: no repo, no file or a bad stanza all mean "not declared" (nil), so Zenify repos
// keep their ZEN/OPS behaviour. why is non-empty when something was wrong rather than merely absent.
func declaredPlane(repo string) (cfg *wt.Config, why string) {
	if repo == "" {
		r, err := repoRoot()
		if err != nil {
			return nil, "not inside a git repo (pass --repo)"
		}
		repo = r
	}
	cfg, err := wt.Load(repo)
	if err != nil {
		return nil, ""
	}
	if cfg.PlaneErr != "" {
		return nil, "ignored the plane stanza in " + repo + "/.claude/worktree.json: " + cfg.PlaneErr
	}
	if cfg.Plane == nil {
		return nil, ""
	}
	return cfg, ""
}

// planeKeys lists the project keys a slug, branch or PR title may carry: ZEN, OPS and the repo's own.
func planeKeys(cfg *wt.Config) []string {
	keys := []string{"ZEN", "OPS"}
	if cfg != nil && cfg.Plane != nil {
		for _, k := range keys {
			if k == cfg.Plane.Project {
				return keys
			}
		}
		keys = append(keys, cfg.Plane.Project)
	}
	return keys
}

// planeKeysFor is planeKeys for the repo at root, failing open.
func planeKeysFor(root string) []string {
	cfg, _ := declaredPlane(root)
	return planeKeys(cfg)
}

func newPlaneDeclaredCmd() *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:           "declared [--repo <path>]",
		Short:         "In project Plane mà repo khai báo (JSON): project, keys, labels", //znf:allow-lang
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, why := declaredPlane(repo)
			out := struct {
				Project string   `json:"project"`
				Keys    []string `json:"keys"`
				Labels  []string `json:"labels"`
				Error   string   `json:"error,omitempty"`
			}{Keys: planeKeys(cfg), Labels: []string{}, Error: why}
			if cfg != nil {
				out.Project = cfg.Plane.Project
				out.Labels = cfg.PlaneLabels()
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "repo root (default: git root of cwd)")
	return c
}

func newPlaneCreateCmd() *cobra.Command {
	var project, description, ws, repo string
	var labels []string
	var asJSON bool
	c := &cobra.Command{
		Use:           `create "<title>" [--project ZEN] [--description <text>] [--label group/name]...`,
		Short:         "Tạo work item Plane giao cho chính mình và in key kèm URL", //znf:allow-lang
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return badTrack("expected 1 argument (the title), got %d", len(args))
			}
			proj, lbls := project, labels
			if cfg, _ := declaredPlane(repo); cfg != nil && (proj == "" || strings.EqualFold(proj, cfg.Plane.Project)) {
				proj = cfg.Plane.Project
				lbls = append(cfg.PlaneLabels(), labels...)
			}
			if proj == "" {
				proj = defaultPlaneProject
			}
			item, err := planeCreateFromCwd(ws, proj, args[0], description, lbls)
			if err != nil {
				return err
			}
			for _, w := range item.Warnings {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "plane: warning: "+w)
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(item)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "plane: %s %s\n", item.Key, item.URL)
			return err
		},
	}
	c.Flags().StringVar(&project, "project", "", "Plane project identifier (default: the repo's declared project, else ZEN)")
	c.Flags().StringVar(&description, "description", "", "work item description (plain text)")
	c.Flags().StringSliceVar(&labels, "label", nil, "label name, repeatable; group/name makes a child label under a parent")
	c.Flags().BoolVar(&asJSON, "json", false, "print {key,url,project,labels,warnings} as JSON")
	c.Flags().StringVar(&ws, "workspace", "", "workspace root (default: detected)")
	c.Flags().StringVar(&repo, "repo", "", "repo root whose declared plane stanza applies (default: git root of cwd)")
	return c
}

// newPlaneAutoCmd is the call cook and fix make when a task has no Plane key: it creates the item in
// the repo's declared project and prints only the key. It never fails: no declaration, no PAT or a
// Plane error all print one `plane: auto-create skipped` line on stderr and exit 0 with empty stdout.
func newPlaneAutoCmd() *cobra.Command {
	var description, ws, repo string
	var labels []string
	c := &cobra.Command{
		Use:           `auto "<title>" [--description <text>] [--label group/name]... [--repo <path>]`,
		Short:         "Tự tạo việc Plane ở project repo khai báo, in key; lỗi thì bỏ qua và thoát 0", //znf:allow-lang
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			skip := func(why string) error {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "plane: auto-create skipped: "+why)
				return nil
			}
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return skip("expected 1 non-empty argument (the title)")
			}
			cfg, why := declaredPlane(repo)
			if cfg == nil {
				if why != "" {
					return skip(why)
				}
				return nil // repo declares no Plane project: nothing to do, say nothing
			}
			item, err := planeCreateFromCwd(ws, cfg.Plane.Project, args[0], description, append(cfg.PlaneLabels(), labels...))
			if err != nil {
				return skip(err.Error())
			}
			for _, w := range item.Warnings {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "plane: warning: "+w)
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), item.Key)
			return err
		},
	}
	c.Flags().StringVar(&description, "description", "", "work item description (plain text)")
	c.Flags().StringSliceVar(&labels, "label", nil, "extra label, repeatable (the repo's declared labels are always added)")
	c.Flags().StringVar(&ws, "workspace", "", "workspace root (default: detected)")
	c.Flags().StringVar(&repo, "repo", "", "repo root (default: git root of cwd)")
	return c
}

// planeCreateFromCwd resolves the workspace and PAT, then creates the item.
func planeCreateFromCwd(ws, project, title, description string, labels []string) (planeCreated, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return planeCreated{}, exitcode.New(exitcode.Fail, err)
	}
	wsDir, _, ok := resolveWorkspace(cwd, ws, os.Getenv, os.UserHomeDir)
	if !ok {
		return planeCreated{}, exitcode.New(exitcode.BadArgs, errors.New("no workspace found; pass --workspace"))
	}
	conn, err := planeConnect(wsDir)
	if err != nil {
		return planeCreated{}, exitcode.New(exitcode.Fail, err)
	}
	if conn == nil {
		return planeCreated{}, exitcode.New(exitcode.BadArgs, errors.New("plane is not set up: the manifest has no plane or "+planePATKey+" is empty; run `zenify up --apply`"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), trackGhTimeout)
	defer cancel()
	item, err := planeCreate(conn.api(ctx), conn, project, title, description, labels)
	if err != nil {
		return planeCreated{}, exitcode.New(exitcode.Fail, err)
	}
	return item, nil
}

// planeCreated is the result of creating one work item.
type planeCreated struct {
	Key      string   `json:"key"`
	URL      string   `json:"url"`
	Project  string   `json:"project"`
	Labels   []string `json:"labels"`
	Warnings []string `json:"warnings,omitempty"`
}

// planeCreate creates a work item assigned to the PAT's owner. A label that cannot be resolved or
// created is reported in Warnings and left off; the item is still created.
func planeCreate(p planeAPI, c *planeConn, project, title, description string, labels []string) (planeCreated, error) {
	var me struct {
		ID string `json:"id"`
	}
	if err := p.do(http.MethodGet, "/users/me/", nil, &me); err != nil {
		return planeCreated{}, err
	}
	if me.ID == "" {
		return planeCreated{}, errors.New("/users/me/ returned no id")
	}
	wsPath := "/workspaces/" + url.PathEscape(c.ws) + "/projects/"
	projects, err := planeList[struct {
		ID         string `json:"id"`
		Identifier string `json:"identifier"`
	}](p, wsPath)
	if err != nil {
		return planeCreated{}, err
	}
	var id, ident string
	for _, pr := range projects {
		if strings.EqualFold(pr.Identifier, project) {
			id, ident = pr.ID, pr.Identifier
			break
		}
	}
	if id == "" {
		return planeCreated{}, fmt.Errorf("no Plane project with identifier %q in workspace %s", project, c.ws)
	}
	body := map[string]any{"name": title, "assignees": []string{me.ID}}
	if description != "" {
		body["description_html"] = "<p>" + html.EscapeString(description) + "</p>"
	}
	out := planeCreated{Project: ident, Labels: []string{}}
	if len(labels) > 0 {
		ids, applied, warns := resolvePlaneLabels(p, wsPath+url.PathEscape(id)+"/labels/", labels)
		out.Warnings = warns
		out.Labels = applied
		if len(ids) > 0 {
			body["labels"] = ids
		}
	}
	var wi struct {
		SequenceID int `json:"sequence_id"`
	}
	err = p.do(http.MethodPost, wsPath+url.PathEscape(id)+"/work-items/", body, &wi)
	if err != nil && body["labels"] != nil && planeRejectedLabels(err) {
		// Labels are best effort: a Plane that refuses them must not cost the item. Only a definitive 4xx
		// that names labels retries: any other failure (undecodable 2xx, dropped connection, 5xx) may
		// have written the item, and a second POST would create a duplicate.
		delete(body, "labels")
		out.Labels = []string{}
		out.Warnings = append(out.Warnings, fmt.Sprintf("item refused with labels, created without them: %v", err))
		err = p.do(http.MethodPost, wsPath+url.PathEscape(id)+"/work-items/", body, &wi)
	}
	if err != nil {
		return planeCreated{}, err
	}
	if wi.SequenceID == 0 {
		return planeCreated{}, errors.New("plane created the work item but returned no sequence_id")
	}
	out.Key = fmt.Sprintf("%s-%d", ident, wi.SequenceID)
	out.URL = fmt.Sprintf("%s/%s/browse/%s/", c.browse, c.ws, out.Key)
	return out, nil
}

// planeRejectedLabels reports whether err is a 4xx (not 429) answer whose body names labels, i.e. the
// server definitively refused the item because of them and created nothing.
func planeRejectedLabels(err error) bool {
	var se *planeStatusError
	if !errors.As(err, &se) || se.status < 400 || se.status >= 500 || se.status == http.StatusTooManyRequests {
		return false
	}
	return strings.Contains(strings.ToLower(se.body), "label")
}

type planeLabel struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Parent json.RawMessage `json:"parent"` // absent = this Plane does not report it; null or "" = top level
}

// parentID reports a label's parent id and whether the list said anything about it.
func (l planeLabel) parentID() (string, bool) {
	if len(l.Parent) == 0 {
		return "", false
	}
	var s *string
	if json.Unmarshal(l.Parent, &s) != nil || s == nil {
		return "", true
	}
	return *s, true
}

// resolvePlaneLabels maps label names to ids, creating what is missing. "group/name" is a child
// `name` under a parent `group`; a bare name is a top-level label. It returns the ids to attach,
// the names it applied and a warning per name it had to skip (fail open).
func resolvePlaneLabels(p planeAPI, path string, names []string) (ids, applied, warns []string) {
	existing, err := planeList[planeLabel](p, path)
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("cannot list labels, none attached: %v", err)}
	}
	// ensure finds a label by name under parent ("" = top level) or creates it.
	ensure := func(name, parent string) (string, error) {
		var byName []planeLabel
		for _, l := range existing {
			if !strings.EqualFold(l.Name, name) {
				continue
			}
			if pid, known := l.parentID(); known && pid == parent {
				return l.ID, nil
			}
			byName = append(byName, l)
		}
		// A Plane that does not report parents on the list: a single same-name label is the one.
		if len(byName) == 1 {
			if _, known := byName[0].parentID(); !known {
				return byName[0].ID, nil
			}
		}
		req := map[string]any{"name": name}
		if parent != "" {
			req["parent"] = parent
		}
		var created planeLabel
		if err := p.do(http.MethodPost, path, req, &created); err != nil {
			return "", err
		}
		if created.ID == "" {
			return "", errors.New("plane created the label but returned no id")
		}
		pj, _ := json.Marshal(parent)
		created.Name, created.Parent = name, pj
		existing = append(existing, created)
		return created.ID, nil
	}
	seen := map[string]bool{}
	for _, raw := range names {
		raw = strings.TrimSpace(raw)
		if raw == "" || seen[strings.ToLower(raw)] {
			continue
		}
		seen[strings.ToLower(raw)] = true
		parts := strings.Split(raw, "/")
		if len(parts) > 2 || parts[0] == "" || parts[len(parts)-1] == "" {
			warns = append(warns, fmt.Sprintf("label %q skipped: use name or group/name", raw))
			continue
		}
		parent := ""
		if len(parts) == 2 {
			pid, err := ensure(strings.TrimSpace(parts[0]), "")
			if err != nil {
				warns = append(warns, fmt.Sprintf("label %q not attached: %v", raw, err))
				continue
			}
			parent = pid
		}
		id, err := ensure(strings.TrimSpace(parts[len(parts)-1]), parent)
		if err != nil {
			warns = append(warns, fmt.Sprintf("label %q skipped: %v", raw, err))
			continue
		}
		ids = append(ids, id)
		applied = append(applied, raw)
	}
	return ids, applied, warns
}
