package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

var planeItemKey = regexp.MustCompile(`^[A-Z][A-Z0-9]*-[0-9]+$`)

func newPlaneRelateCmd() *cobra.Command {
	var blockedBy []string
	var ws string
	c := &cobra.Command{
		Use:           "relate <KEY> --blocked-by <KEY>[,<KEY>...]",
		Short:         "Ghi quan hệ blocked by giữa các work item Plane", //znf:allow-lang
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return badTrack("expected 1 argument (the work item key), got %d", len(args))
			}
			if len(blockedBy) == 0 {
				return badTrack("--blocked-by is required")
			}
			key := strings.ToUpper(strings.TrimSpace(args[0]))
			var blockers []string
			seen := map[string]bool{}
			for _, b := range blockedBy {
				b = strings.ToUpper(strings.TrimSpace(b))
				if !seen[b] {
					seen[b] = true
					blockers = append(blockers, b)
				}
			}
			for _, k := range append([]string{key}, blockers...) {
				if !planeItemKey.MatchString(k) {
					return badTrack("%q is not a work item key like ZEN-12", k)
				}
			}
			if seen[key] {
				return badTrack("%s cannot be blocked by itself", key)
			}
			cwd, err := os.Getwd()
			if err != nil {
				return exitcode.New(exitcode.Fail, err)
			}
			wsDir, _, ok := resolveWorkspace(cwd, ws, os.Getenv, os.UserHomeDir)
			if !ok {
				return exitcode.New(exitcode.BadArgs, errors.New("no workspace found; pass --workspace"))
			}
			conn, err := planeConnect(wsDir)
			if err != nil {
				return exitcode.New(exitcode.Fail, err)
			}
			if conn == nil {
				return exitcode.New(exitcode.BadArgs, errors.New("plane is not set up: the manifest has no plane or "+planePATKey+" is empty; run `zenify up --apply`"))
			}
			ctx, cancel := context.WithTimeout(context.Background(), trackGhTimeout)
			defer cancel()
			added, had, err := planeRelate(conn.api(ctx), conn.ws, key, blockers)
			if err != nil {
				return exitcode.New(exitcode.Fail, err)
			}
			if len(added) > 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "plane: %s blocked by %s: added\n", key, strings.Join(added, ", "))
			}
			if len(had) > 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "plane: %s blocked by %s: already set\n", key, strings.Join(had, ", "))
			}
			return nil
		},
	}
	c.Flags().StringSliceVar(&blockedBy, "blocked-by", nil, "key of a work item that must finish first, repeatable or comma-separated")
	c.Flags().StringVar(&ws, "workspace", "", "workspace root (default: detected)")
	return c
}

// planeRelate records that key is blocked by each of blockers and returns the ones it added and the
// ones already there. Every key is resolved and checked before the single POST: Plane's v1 API has
// no call that removes a relation, so a wrong one can only be undone by hand in the UI.
func planeRelate(p planeAPI, ws, key string, blockers []string) (added, had []string, err error) {
	type ref struct {
		ID      string `json:"id"`
		Project string `json:"project"`
	}
	resolve := func(k string) (ref, error) {
		var r ref
		if err := p.do(http.MethodGet, "/workspaces/"+url.PathEscape(ws)+"/work-items/"+k+"/", nil, &r); err != nil {
			return ref{}, fmt.Errorf("%s: %w", k, err)
		}
		if r.ID == "" || r.Project == "" {
			return ref{}, fmt.Errorf("%s: plane returned no id or project", k)
		}
		return r, nil
	}
	item, err := resolve(key)
	if err != nil {
		return nil, nil, err
	}
	path := "/workspaces/" + url.PathEscape(ws) + "/projects/" + url.PathEscape(item.Project) + "/work-items/" + url.PathEscape(item.ID) + "/relations/"
	type related struct {
		IssueID string `json:"issue_id"`
	}
	var now struct {
		BlockedBy []related `json:"blocked_by"`
		Blocking  []related `json:"blocking"`
	}
	if err := p.do(http.MethodGet, path, nil, &now); err != nil {
		return nil, nil, err
	}
	has := func(list []related, id string) bool {
		for _, r := range list {
			if r.IssueID == id {
				return true
			}
		}
		return false
	}
	var ids []string
	for _, b := range blockers {
		r, err := resolve(b)
		if err != nil {
			return nil, nil, err
		}
		// ZEN-1 and ZEN-01 are the same item to Plane, so compare ids, not keys.
		if r.ID == item.ID {
			return nil, nil, fmt.Errorf("%s and %s are the same work item; nothing added", key, b)
		}
		if slices.Contains(ids, r.ID) {
			continue
		}
		if has(now.Blocking, r.ID) {
			return nil, nil, fmt.Errorf("%s is already blocked by %s; nothing added", b, key)
		}
		if has(now.BlockedBy, r.ID) {
			had = append(had, b)
			continue
		}
		ids = append(ids, r.ID)
		added = append(added, b)
	}
	if len(ids) == 0 {
		return nil, had, nil
	}
	var made []struct {
		ID string `json:"id"`
	}
	if err := p.do(http.MethodPost, path, map[string]any{"relation_type": "blocked_by", "issues": ids}, &made); err != nil {
		return nil, nil, err
	}
	if len(made) < len(ids) {
		return nil, nil, fmt.Errorf("plane recorded %d of %d relations on %s", len(made), len(ids), key)
	}
	return added, had, nil
}
